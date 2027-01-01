package claude

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	claudecli "github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Claude-only chat events.
const (
	eventSubagentUsage = "chat:subagent_usage"
	eventToolEvent     = "chat:tool_event"
	eventCompacted     = "chat:compacted"
	eventAPIRetry      = "chat:api-retry"
	eventMonitorWait   = "chat:monitor_wait"
)

type subagentUsageEvent struct {
	SessionID  string              `json:"session_id"`
	WorktreeID string              `json:"worktree_id"`
	ToolUseID  string              `json:"tool_use_id"`
	Usage      model.SubagentUsage `json:"usage"`
}

// toolEventEvent is chat:tool_event: live events of a long-running tool
// (Monitor) while it is armed. kind is monitor_event, monitor_status, or
// monitor_done.
type toolEventEvent struct {
	SessionID  string      `json:"session_id"`
	WorktreeID string      `json:"worktree_id"`
	ToolUseID  string      `json:"tool_use_id"`
	Kind       string      `json:"kind"`
	Payload    model.Value `json:"payload"`
	TsMs       uint64      `json:"ts_ms"`
}

// monitorWaitEvent is chat:monitor_wait: the reply is complete and the run
// stays open only for the Monitors in description. "" ends the wait.
type monitorWaitEvent struct {
	SessionID   string `json:"session_id"`
	WorktreeID  string `json:"worktree_id"`
	Description string `json:"description"`
}

type compactedEvent struct {
	SessionID  string                `json:"session_id"`
	WorktreeID string                `json:"worktree_id"`
	Metadata   model.CompactMetadata `json:"metadata"`
}

// apiRetryEvent is chat:api-retry: the CLI retries a failed API request.
type apiRetryEvent struct {
	SessionID    string  `json:"session_id"`
	WorktreeID   string  `json:"worktree_id"`
	Attempt      uint64  `json:"attempt"`
	MaxRetries   uint64  `json:"max_retries"`
	RetryDelayMs uint64  `json:"retry_delay_ms"`
	Error        *string `json:"error"`
}

// response is one tailed Claude run.
type response struct {
	content       string
	sessionID     string
	toolCalls     []model.ToolCall
	contentBlocks []model.ContentBlock
	cancelled     bool
	usage         *model.UsageData
	// Prompt size and model of the latest main-agent API call.
	contextTokens uint64
	contextModel  string
	// restoresCost: the CLI's total_cost_usd includes the earlier runs of a
	// resumed session.
	restoresCost bool
	// errorEmitted: chat:error was emitted for a failed turn.
	errorEmitted bool
	// errorText is the chat:error text, for auth-failure detection.
	errorText string
	// sessionNotFound: --resume got an id the CLI does not know. No
	// chat:error is emitted; the caller clears the stale id and retries.
	sessionNotFound bool
}

// claudeSessionNotFoundText is what the CLI prints (plain line or
// result.errors) when --resume gets an unknown session id.
const claudeSessionNotFoundText = "No conversation found with session ID"

func isSessionNotFoundText(text string) bool {
	return strings.Contains(text, claudeSessionNotFoundText)
}

// Tail timeouts. Variables so tests can shorten them.
var (
	// startupTimeout waits for the first Claude output (API connection).
	startupTimeout = 120 * time.Second
	// startupDeathGrace: a process that died this long after spawn with no
	// output failed to start.
	startupDeathGrace = 5 * time.Second
	// deadProcessTimeout: after output, a dead process with no new output
	// for this long ended the run.
	deadProcessTimeout = 2 * time.Second
)

type monitorArm struct {
	armedAt   time.Time
	timeoutMs uint64
	// initialTurnFinished: the first result after arming was seen, so later
	// assistant turns are per-notification wake-ups.
	initialTurnFinished bool
	// taskID is empty until the CLI started the Monitor.
	taskID      string
	description string
}

type streamToolUse struct {
	index int
	id    string
	name  string
	input any
}

// tail is the state of tailing one Claude run log.
type tail struct {
	rt         *core.Runtime
	ev         backend.Events
	sessionID  string
	worktreeID string
	runID      string
	pid        int
	coalescer  *proc.ChunkCoalescer
	dumpPath   string

	resp   response
	stream textStream
	// heldToolBlocks are subagent tool blocks that came while a text streams.
	// They would cut the text in two.
	heldToolBlocks []string

	seenToolUseIDs      map[string]bool
	pendingStreamTools  map[int]streamToolUse
	pendingStreamInputs map[int]string
	completed           bool
	userCancelled       bool
	startupFailed       bool
	errorLines          []string
	// apiError: API failure reported in the stream. Kept out of the
	// transcript so the turn fails instead of completing (#780).
	apiError *string
	// resultSucceeded: a result with is_error false was seen. Plain stderr
	// lines then do not fail the turn (#977).
	resultSucceeded bool
	// armedMonitors: Monitor tool uses the CLI keeps the stream open for. The
	// run ends on "result" only once none is armed. They disarm on their
	// timeout (+5s), cancel, or process death, never on a tool_result.
	armedMonitors  map[string]*monitorArm
	monitorOrder   []string
	sawFinalResult bool
	// betweenTurns: the last turn ended and no new one started.
	betweenTurns bool
	// turnEnded: a result came and no chat text since.
	turnEnded bool
	// compacting is the last chat:compacting state.
	compacting bool
	// monitorWait is the last chat:monitor_wait description.
	monitorWait string
	// hostBacked runs (steerable) can have several results; only the host's
	// exit marker ends them.
	hostBacked           bool
	hostExited           bool
	receivedClaudeOutput bool
}

func newTail(rt *core.Runtime, sessionID, worktreeID, outputFile string, pid int) *tail {
	t := &tail{
		rt:                  rt,
		ev:                  backend.NewEvents(rt, sessionID, worktreeID),
		sessionID:           sessionID,
		worktreeID:          worktreeID,
		runID:               backend.RunIDFromOutputFile(outputFile),
		pid:                 pid,
		coalescer:           proc.NewChunkCoalescer(),
		seenToolUseIDs:      map[string]bool{},
		pendingStreamTools:  map[int]streamToolUse{},
		pendingStreamInputs: map[int]string{},
		armedMonitors:       map[string]*monitorArm{},
	}
	if os.Getenv("JEAN_DUMP_STREAM") == "1" {
		dir := filepath.Join(rt.DataDir, "debug")
		_ = os.MkdirAll(dir, 0o755)
		t.dumpPath = filepath.Join(dir, "stream-"+sessionID+".jsonl")
	}
	return t
}

// tailOutput tails a run log that a detached Claude CLI (or the Claude
// host) appends to and emits chat events as lines arrive. It returns on the
// final result (the host exit marker for host-backed runs), a blocking tool
// (AskUserQuestion, ExitPlanMode: the process is killed), cancel, process
// death, or the startup timeout.
func tailOutput(rt *core.Runtime, sessionID, worktreeID, outputFile string, pid int) (response, error) {
	t := newTail(rt, sessionID, worktreeID, outputFile, pid)
	tailer, err := proc.NewTailerFromStart(outputFile)
	if err != nil {
		return response{}, err
	}
	defer tailer.Close()
	defer t.setMonitorWait("")

	cancelled := false
	startedAt := time.Now()
	lastOutput := time.Now()
	for {
		lines, err := tailer.Poll()
		if err != nil {
			return response{}, err
		}
		hadData := len(lines) > 0
		if hadData {
			lastOutput = time.Now()
		}
		for _, line := range lines {
			if t.handleLine(line) {
				return t.resp, nil
			}
		}
		// Flush before the monitor sweep, completion checks, and sleep so
		// text is not held while idle.
		t.flushChunks()
		t.expireMonitors()
		t.setMonitorWait(t.waitingMonitors())

		if t.hostExited {
			if !t.sawFinalResult {
				// Claude exited without a result: same as a dead process.
				cancelled = true
			}
			break
		}
		if t.completed && !t.hostBacked {
			break
		}
		// Cancel removes the process from the registry. PID-scoped, so a
		// newer run of the session does not keep this tailer alive.
		if !registry.IsProcessRegistered(sessionID, pid) {
			t.userCancelled = true
			cancelled = true
			break
		}
		alive := platform.IsProcessAlive(pid)
		if t.receivedClaudeOutput {
			if !alive && time.Since(lastOutput) > deadProcessTimeout {
				cancelled = true
				break
			}
		} else {
			elapsed := time.Since(startedAt)
			if !alive && elapsed > startupDeathGrace {
				log.Printf("Process %d died during startup after %.1fs with no Claude output", pid, elapsed.Seconds())
				cancelled = true
				t.startupFailed = true
				break
			}
			if elapsed > startupTimeout {
				log.Printf("Startup timeout (%s) exceeded waiting for Claude output, process_alive: %t", startupTimeout, alive)
				cancelled = true
				t.startupFailed = true
				break
			}
		}
		time.Sleep(proc.NextPollInterval(hadData, time.Since(lastOutput)))
	}
	t.resp.cancelled = cancelled
	t.flushChunks()
	t.drainMonitors()

	// Surface CLI errors when the process failed with no meaningful output.
	if cancelled || (t.resp.content == "" && !t.receivedClaudeOutput) {
		if remaining, err := tailer.Poll(); err == nil {
			for _, line := range remaining {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.Contains(trimmed, `"_run_meta"`) {
					continue
				}
				if _, ok := parseLine(trimmed); !ok {
					t.errorLines = append(t.errorLines, trimmed)
				}
			}
		}
		if drained := strings.TrimSpace(tailer.DrainBuffer()); drained != "" {
			t.errorLines = append(t.errorLines, drained)
		}
	}
	if _, err := t.finish(); err != nil {
		return response{}, err
	}
	t.keepPartialText()
	return t.resp, nil
}

// finish turns the end state into the response and emits the terminal
// chat:error, if any.
func (t *tail) finish() (response, error) {
	for _, line := range t.errorLines {
		if isSessionNotFoundText(line) {
			t.resp.sessionNotFound = true
		}
	}
	if t.resp.sessionNotFound && !t.userCancelled && t.resp.content == "" && len(t.resp.toolCalls) == 0 {
		log.Printf("Claude CLI could not resume session for %s: conversation not found", t.sessionID)
		return t.resp, nil
	}
	t.resp.sessionNotFound = false

	if msg, ok := startupFailureMessage(t.startupFailed, t.userCancelled, t.resp.content, t.errorLines); ok {
		// A startup timeout can leave a live process behind.
		if platform.IsProcessAlive(t.pid) {
			killProcessTree(t.pid)
		}
		t.ev.Error(msg)
		return response{}, fmt.Errorf("%s", msg)
	}

	// API / is_error failures fail the turn even after partial output (the
	// caller keeps the partial content); user cancel wins.
	switch {
	case t.apiError != nil && !t.userCancelled:
		t.emitError(*t.apiError)
	case len(t.errorLines) > 0 && t.resultSucceeded:
		// stderr warnings of a finished turn
	case len(t.errorLines) > 0 && t.resp.content == "":
		t.emitError("Claude CLI failed: " + strings.Join(t.errorLines, "\n"))
	}
	return t.resp, nil
}

func (t *tail) emitError(msg string) {
	t.resp.errorEmitted = true
	t.resp.errorText = msg
	t.ev.Error(msg)
}

func startupFailureMessage(startupFailed, userCancelled bool, content string, errorLines []string) (string, bool) {
	if !startupFailed || userCancelled || content != "" {
		return "", false
	}
	if len(errorLines) > 0 {
		return "Claude CLI failed: " + strings.Join(errorLines, "\n"), true
	}
	return "Claude CLI produced no output and was stopped. It may have failed to start; " +
		"check the Claude CLI installation and, in WSL mode, the distro configuration.", true
}

// killProcessTree kills a detached Claude CLI and its children, like cancel.
func killProcessTree(pid int) {
	if pid <= 1 {
		return
	}
	if err := platform.KillProcessTree(pid); err != nil {
		log.Printf("Failed to kill Claude process group %d: %v", pid, err)
		if err := platform.KillProcess(pid); err != nil {
			log.Printf("Failed to kill Claude process %d: %v", pid, err)
		}
	}
}

func (t *tail) flushChunks() {
	if batch := t.coalescer.Flush(); batch != "" {
		t.ev.Chunk(batch, t.runID)
	}
}

// pushText records one complete text and emits what was not streamed yet.
func (t *tail) pushText(text string) {
	text = t.recordText(text)
	if rest, ok := strings.CutPrefix(text, t.stream.shown); ok {
		t.emitText(rest)
	} else {
		// The streamed text was another one. Show both until the turn ends
		// and history replaces them.
		t.emitText("\n\n" + text)
	}
	t.closeStream()
}

// closeStream ends the streamed text and emits what waited for it.
func (t *tail) closeStream() {
	t.stream = textStream{}
	if len(t.heldToolBlocks) == 0 {
		return
	}
	t.flushChunks()
	for _, id := range t.heldToolBlocks {
		t.ev.ToolBlock(id)
	}
	t.heldToolBlocks = nil
}

// recordText adds one text to the reply and returns it with its separator.
func (t *tail) recordText(text string) string {
	if t.turnEnded {
		t.turnEnded = false
		text = store.TurnSeparator(t.resp.contentBlocks) + text
	}
	t.resp.content += text
	t.resp.contentBlocks = append(t.resp.contentBlocks, model.TextBlock(text))
	return text
}

func (t *tail) emitText(text string) {
	if batch := t.coalescer.Push(text); batch != "" {
		t.ev.Chunk(batch, t.runID)
	}
}

// textStream is the text block the CLI streams now. The complete assistant
// message repeats its text and closes it (pushText).
type textStream struct {
	open bool
	text string
	// shown is the emitted part, with the turn separator.
	shown string
}

// streamText handles the partial-message events of the main agent's text. It
// returns true for a text delta.
func (t *tail) streamText(event any) bool {
	switch strOr(event, "type", "") {
	case "message_start":
		t.abandonStream()
	case "content_block_start":
		if strOr(field(event, "content_block"), "type", "") == "text" {
			t.abandonStream()
			// Text of an armed Monitor can belong to its event log, which
			// only the complete message tells.
			t.stream.open = len(t.armedMonitors) == 0
		}
	case "content_block_delta":
		delta := field(event, "delta")
		if strOr(delta, "type", "") != "text_delta" {
			return false
		}
		if !t.stream.open {
			return true
		}
		t.stream.text += strOr(delta, "text", "")
		if store.MayBeHiddenClaudeText(t.stream.text) {
			return true
		}
		text := t.stream.text
		if t.turnEnded {
			text = store.TurnSeparator(t.resp.contentBlocks) + text
		}
		t.emitText(text[len(t.stream.shown):])
		t.stream.shown = text
		return true
	}
	return false
}

// abandonStream drops a streamed text that got no complete message: the CLI
// retries the API call.
func (t *tail) abandonStream() {
	if t.stream.shown != "" {
		t.emitText("\n\n")
	}
	t.closeStream()
}

// keepPartialText keeps a text that was cut off (cancel, crash) in the reply,
// as the history parser does.
func (t *tail) keepPartialText() {
	if t.stream.shown != "" {
		t.recordText(t.stream.text)
		t.closeStream()
	}
}

func (t *tail) emit(event string, payload any) {
	if err := t.rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s: %v", event, err)
	}
}

func (t *tail) toolEvent(toolUseID, kind string, payload model.Value) {
	t.emit(eventToolEvent, toolEventEvent{
		SessionID: t.sessionID, WorktreeID: t.worktreeID,
		ToolUseID: toolUseID, Kind: kind, Payload: payload, TsMs: uint64(time.Now().UnixMilli()),
	})
}

// waitingMonitors names the running Monitors while no turn runs, else "".
func (t *tail) waitingMonitors() string {
	if !t.betweenTurns {
		return ""
	}
	var names []string
	for _, id := range t.monitorOrder {
		if arm := t.armedMonitors[id]; arm.taskID != "" {
			names = append(names, arm.description)
		}
	}
	return strings.Join(names, ", ")
}

func (t *tail) setMonitorWait(description string) {
	if description == t.monitorWait {
		return
	}
	t.monitorWait = description
	registry.SetMonitorWait(t.sessionID, description)
	t.emit(eventMonitorWait, monitorWaitEvent{SessionID: t.sessionID, WorktreeID: t.worktreeID, Description: description})
	if description != "" && t.hostBacked {
		// The reply is complete, so queued prompts need not wait for the Monitor.
		backend.QueueService().TriggerQueueSteer(t.rt, model.BackendClaude, t.worktreeID, "", t.sessionID)
	}
}

func (t *tail) armMonitor(id string, arm *monitorArm) {
	if _, ok := t.armedMonitors[id]; !ok {
		t.monitorOrder = append(t.monitorOrder, id)
	}
	t.armedMonitors[id] = arm
}

func (t *tail) disarmMonitor(id string) {
	delete(t.armedMonitors, id)
	for i, m := range t.monitorOrder {
		if m == id {
			t.monitorOrder = append(t.monitorOrder[:i], t.monitorOrder[i+1:]...)
			break
		}
	}
}

// handleLine processes one run log line. It returns true when a blocking
// tool ended the run (the process is already killed).
func (t *tail) handleLine(line string) bool {
	if strings.TrimSpace(line) == "" || strings.Contains(line, `"_run_meta"`) {
		return false
	}
	switch store.ClaudeHostMarkerType(line) {
	case store.ClaudeHostExitType:
		t.hostExited = true
		return false
	case store.ClaudeHostStartType:
		t.hostBacked = true
		return false
	}
	t.receivedClaudeOutput = true
	if t.dumpPath != "" {
		if f, err := os.OpenFile(t.dumpPath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644); err == nil {
			_, _ = f.WriteString(line + "\n")
			f.Close()
		}
	}

	msg, ok := parseLine(line)
	if !ok {
		trimmed := strings.TrimSpace(line)
		if isSessionNotFoundText(trimmed) {
			t.resp.sessionNotFound = true
		}
		if trimmed != "" {
			t.errorLines = append(t.errorLines, trimmed)
		}
		return false
	}

	if sid, ok := str(msg, "session_id"); ok && sid != "" {
		t.resp.sessionID = sid
	}
	// Reset for root-level lines, or parallel Tasks get the wrong parent.
	var parent *string
	if p, ok := str(msg, "parent_tool_use_id"); ok {
		parent = &p
	}
	msgType := strOr(msg, "type", "")

	// Streamed text must not wait for, or flush at, each delta line.
	if msgType == "stream_event" && parent == nil && t.streamText(field(msg, "event")) {
		t.betweenTurns = false
		return false
	}

	// Non-assistant lines can emit other events or end the stream: flush
	// buffered text first to keep event order.
	if msgType != "assistant" {
		t.flushChunks()
	}

	if id, usage, ok := store.ApplyClaudeSubagentUsage(t.resp.toolCalls, msg); ok {
		t.emit(eventSubagentUsage, subagentUsageEvent{SessionID: t.sessionID, WorktreeID: t.worktreeID, ToolUseID: id, Usage: usage})
	}

	if msgType == "stream_event" {
		if tool, ok := streamEventToolUse(msg); ok {
			delete(t.pendingStreamInputs, tool.index)
			t.pendingStreamTools[tool.index] = tool
			return false
		}
		if index, partial, ok := streamEventInputDelta(msg); ok {
			tool, ok := t.pendingStreamTools[index]
			if !ok || t.seenToolUseIDs[tool.id] {
				return false
			}
			t.pendingStreamInputs[index] += partial
			input, ok := streamedToolInput(tool.input, t.pendingStreamInputs[index])
			if !ok {
				return false
			}
			if tool.name == "AskUserQuestion" || tool.name == "ExitPlanMode" {
				t.addToolCall(tool.id, tool.name, value(input), parent)
				t.ev.ToolBlock(tool.id)
				killProcessTree(t.pid)
				t.resp.usage = nil
				return true
			}
			return false
		}
	}

	if startsTurn(msg) {
		t.betweenTurns = false
	}
	switch msgType {
	case "steered_user_message":
		// Written by the Claude host when it accepts a steer.
		if text, ok := str(msg, "text"); ok {
			// The next turn answers the user; it is not a Monitor wake-up.
			t.betweenTurns = false
			for _, arm := range t.armedMonitors {
				arm.initialTurnFinished = false
			}
			t.resp.contentBlocks = append(t.resp.contentBlocks, model.UserInputBlock(text))
			// Skip when Jean already showed it when it sent the steer.
			if !takeAnnouncedSteer(t.sessionID, text) {
				t.ev.Steered(text)
			}
		}
	case "assistant":
		return t.handleAssistant(msg, parent)
	case "user":
		t.handleUser(msg)
	case "result":
		t.handleResult(msg)
	case "system":
		t.handleSystem(msg)
	case "rate_limit_event":
		// Free usage data: keeps the Usage UI fresh without the OAuth API.
		if claudecli.RecordRateLimitEvent([]byte(line)) {
			t.rt.EmitCacheInvalidation("claude-usage")
		}
	default:
		// Forward only lines that reference an armed Monitor, so stream
		// deltas do not flood the UI.
		if len(t.armedMonitors) > 0 {
			id, ok := str(msg, "tool_use_id")
			if !ok {
				id, ok = str(field(msg, "message"), "tool_use_id")
			}
			if ok && t.armedMonitors[id] != nil {
				t.toolEvent(id, "monitor_event", value(msg))
			}
		}
	}
	return false
}

func (t *tail) addToolCall(id, name string, input model.Value, parent *string) {
	t.seenToolUseIDs[id] = true
	t.resp.toolCalls = append(t.resp.toolCalls, model.ToolCall{ID: id, Name: name, Input: input, ParentToolUseID: parent})
	t.resp.contentBlocks = append(t.resp.contentBlocks, model.ToolUseBlock(id))
	p := ""
	if parent != nil {
		p = *parent
	}
	t.ev.ToolUse(id, name, input, p)
}

func (t *tail) handleAssistant(msg any, parent *string) bool {
	// A wake-up turn of an armed Monitor whose first post-arm result fired:
	// its text goes to that Monitor's event log.
	monitorTextTarget := ""
	for _, id := range t.monitorOrder {
		if t.armedMonitors[id].initialTurnFinished {
			monitorTextTarget = id
			break
		}
	}

	// Synthetic API-error message (auth, billing, overload): always a failed
	// turn, kept out of the transcript.
	if text, ok := assistantAPIErrorText(msg); ok {
		t.apiError = &text
		return false
	}
	// Subagent text and thinking belong to the subagent; its tool calls stay.
	isSubagent := parent != nil
	if !isSubagent {
		t.resp.noteContext(field(msg, "message"))
	}

	for _, block := range array(field(msg, "message"), "content") {
		switch strOr(block, "type", "") {
		case "text":
			if isSubagent {
				continue
			}
			text, ok := str(block, "text")
			if !ok {
				continue
			}
			// CLI placeholder when thinking starts before any text.
			if text == "(no content)" || model.IsClaudeCompactionSummaryText(text) {
				t.closeStream()
				continue
			}
			t.handleAssistantText(text, monitorTextTarget)
		case "tool_use":
			if t.handleToolUse(block, parent) {
				return true
			}
		case "thinking":
			if isSubagent {
				continue
			}
			if thinking, ok := str(block, "thinking"); ok && thinking != "" {
				t.flushChunks()
				t.resp.contentBlocks = append(t.resp.contentBlocks, model.ThinkingBlock(thinking))
				t.ev.Thinking(thinking)
			}
		}
	}
	return false
}

// handleAssistantText strips "[Monitor notification...]" lines (CLI-baked
// Monitor stdout mixed into Claude's text) out of chat into the Monitor's
// event log, and routes the whole block there on a wake-up turn.
func (t *tail) handleAssistantText(text, monitorTextTarget string) {
	monitorTarget := monitorTextTarget
	if monitorTarget == "" && len(t.monitorOrder) > 0 {
		monitorTarget = t.monitorOrder[0]
	}
	var chat strings.Builder
	for _, raw := range splitInclusive(text, '\n') {
		trimmed := strings.TrimSuffix(raw, "\n")
		isNotification := strings.HasPrefix(strings.TrimLeftFunc(trimmed, unicode.IsSpace), "[Monitor notification")
		if !isNotification && monitorTextTarget == "" {
			chat.WriteString(raw)
			continue
		}
		if chat.Len() > 0 {
			t.pushText(chat.String())
			chat.Reset()
		}
		if monitorTarget == "" {
			continue
		}
		if line := strings.TrimSpace(trimmed); line != "" {
			// Monitor events must not overtake buffered text.
			t.flushChunks()
			t.toolEvent(monitorTarget, "monitor_event", value(map[string]any{"type": "text", "text": line}))
		}
	}
	if chat.Len() > 0 {
		t.pushText(chat.String())
	}
}

func splitInclusive(s string, sep byte) []string {
	var parts []string
	for s != "" {
		i := strings.IndexByte(s, sep)
		if i < 0 {
			parts = append(parts, s)
			break
		}
		parts = append(parts, s[:i+1])
		s = s[i+1:]
	}
	return parts
}

// handleToolUse records one tool_use block. It returns true for a blocking
// tool (the process is killed and the run ends).
func (t *tail) handleToolUse(block any, parent *string) bool {
	// Tool events must not overtake buffered text.
	t.flushChunks()
	id := strOr(block, "id", "")
	name := strOr(block, "name", "")
	inputAny := field(block, "input")
	if t.seenToolUseIDs[id] {
		return false
	}
	input := value(inputAny)
	t.addToolCall(id, name, input, parent)

	// Track armed Monitors so the first "result" does not close the stream.
	if name == "Monitor" {
		timeoutMs := u64Or(inputAny, "timeout_ms", 60_000)
		t.armMonitor(id, &monitorArm{armedAt: time.Now(), timeoutMs: timeoutMs, description: strOr(inputAny, "description", "Monitor")})
		t.toolEvent(id, "monitor_status", value(map[string]any{"status": "armed", "input": inputAny}))
	}
	// ScheduleWakeup fires the stored prompt back into this session later.
	if name == "ScheduleWakeup" {
		if err := backend.QueueService().ScheduleWakeup(t.rt, t.sessionID, t.worktreeID, id, json.RawMessage(input)); err != nil {
			log.Printf("ScheduleWakeup schedule failed (session=%s): %v", t.sessionID, err)
		}
	}
	if parent != nil && t.stream.shown != "" {
		t.heldToolBlocks = append(t.heldToolBlocks, id)
	} else {
		t.ev.ToolBlock(id)
	}

	if name == "AskUserQuestion" || name == "ExitPlanMode" {
		killProcessTree(t.pid)
		t.resp.usage = nil
		return true
	}
	return false
}

func (t *tail) handleUser(msg any) {
	for _, block := range array(field(msg, "message"), "content") {
		blockType := strOr(block, "type", "")
		// While Monitors are armed, any non-tool_result user block is a live
		// Monitor event (notifications arrive in several shapes).
		if len(t.armedMonitors) > 0 && blockType != "tool_result" {
			targets := t.monitorOrder
			if id, ok := str(block, "tool_use_id"); ok && t.armedMonitors[id] != nil {
				targets = []string{id}
			}
			for _, target := range append([]string(nil), targets...) {
				t.toolEvent(target, "monitor_event", value(block))
			}
			continue
		}
		if blockType != "tool_result" {
			continue
		}
		toolID := strOr(block, "tool_use_id", "")
		// A Monitor that failed to start never sends events.
		if t.armedMonitors[toolID] != nil && isTrue(block, "is_error") {
			t.disarmMonitor(toolID)
			t.toolEvent(toolID, "monitor_done", value(map[string]any{"status": "error"}))
		}
		// An armed Monitor may deliver many tool_results; each goes to its
		// event log only (mirroring it to the output would show it twice).
		if t.armedMonitors[toolID] != nil {
			t.toolEvent(toolID, "monitor_event", value(block))
			continue
		}
		var output string
		if content := field(block, "content"); content != nil {
			output = store.ToolResultContentToString(content)
		}
		isError := store.ToolResultIsError(block)
		for i := range t.resp.toolCalls {
			if t.resp.toolCalls[i].ID == toolID {
				out := output
				t.resp.toolCalls[i].Output = &out
				t.resp.toolCalls[i].IsError = isError
				break
			}
		}
		t.ev.ToolResult(toolID, output, isError)
	}
}

func (t *tail) handleResult(msg any) {
	// is_error results (error_during_execution, error_max_turns, auth...)
	// fail the turn even after partial output; their text is never reply
	// content.
	if errText, ok := resultErrorText(msg); ok {
		if isSessionNotFoundText(errText) {
			t.resp.sessionNotFound = true
		} else {
			t.apiError = &errText
		}
	} else {
		// A later successful turn (Monitor wake-up, CLI retry) supersedes an
		// earlier error.
		t.apiError = nil
		t.resultSucceeded = true
		if t.resp.content == "" {
			if result, ok := str(msg, "result"); ok {
				t.resp.content = result
			}
		}
	}

	// One result per turn; Monitor wake-ups and steers make several turns.
	if usage, ok := msg.(map[string]any)["usage"]; ok {
		t.resp.usage = addResultUsage(t.resp.usage, usage, field(msg, "total_cost_usd"))
		if t.resp.restoresCost {
			t.resp.usage.SessionCostUSD = t.resp.usage.CostUSD
		}
		t.resp.usage.ContextTokens = t.resp.contextTokens
		t.resp.usage.ContextWindow = store.ClaudeContextWindow(field(msg, "modelUsage"), t.resp.contextModel)
	}

	if denials := array(msg, "permission_denials"); len(denials) > 0 {
		var events []model.PermissionDenial
		for _, d := range denials {
			name, ok := str(d, "tool_name")
			if !ok {
				continue
			}
			m, _ := d.(map[string]any)
			input, hasInput := m["tool_input"]
			if !hasInput {
				continue
			}
			toolUseID, ok := str(d, "tool_use_id")
			if !ok {
				continue
			}
			// The user already denied this one live.
			if takeDeniedLive(toolUseID) {
				continue
			}
			// Plan file cleanup denials are benign Claude housekeeping.
			if name == "Bash" {
				if cmd, ok := str(input, "command"); ok && strings.Contains(cmd, ".claude/plans/") && strings.HasPrefix(cmd, "rm ") {
					continue
				}
			}
			events = append(events, model.PermissionDenial{ToolName: name, ToolUseID: toolUseID, ToolInput: value(input)})
		}
		if len(events) > 0 {
			t.emit(backend.EventPermissionDenied, model.PermissionDeniedEvent{SessionID: t.sessionID, WorktreeID: t.worktreeID, Denials: events})
		}
	}

	t.sawFinalResult = true
	t.betweenTurns = true
	t.turnEnded = true
	// Later assistant text of an armed Monitor is a wake-up turn.
	for _, arm := range t.armedMonitors {
		arm.initialTurnFinished = true
	}
	if len(t.armedMonitors) == 0 {
		t.completed = true
	}
}

func (t *tail) handleSystem(msg any) {
	subtype := strOr(msg, "subtype", "")
	switch subtype {
	case "init":
		t.resp.restoresCost = restoresSessionCost(strOr(msg, "claude_code_version", ""))
	case "task_started", "task_updated", "task_notification":
		// Monitor lifecycle. task_started and task_notification carry
		// tool_use_id; task_updated carries task_id only.
		target := ""
		if id, ok := str(msg, "tool_use_id"); ok && t.armedMonitors[id] != nil {
			target = id
		} else if tid, ok := str(msg, "task_id"); ok {
			for _, id := range t.monitorOrder {
				if t.armedMonitors[id].taskID == tid {
					target = id
					break
				}
			}
		}
		if target == "" {
			return
		}
		if subtype == "task_started" {
			if tid, ok := str(msg, "task_id"); ok {
				t.armedMonitors[target].taskID = tid
			}
		}
		status, ok := str(msg, "status")
		if !ok {
			status, _ = str(field(msg, "patch"), "status")
		}
		final := subtype == "task_notification" && store.IsFinalTaskStatus(status)
		kind := "monitor_event"
		switch {
		case final:
			kind = "monitor_done"
		case subtype == "task_started":
			kind = "monitor_status"
		}
		t.toolEvent(target, kind, value(msg))
		if final {
			t.disarmMonitor(target)
			if t.sawFinalResult && len(t.armedMonitors) == 0 {
				t.completed = true
			}
		}
	case "api_retry":
		var errText *string
		if e, ok := str(msg, "error"); ok {
			errText = &e
		}
		t.emit(eventAPIRetry, apiRetryEvent{
			SessionID: t.sessionID, WorktreeID: t.worktreeID,
			Attempt:      u64Or(msg, "attempt", 0),
			MaxRetries:   u64Or(msg, "max_retries", 0),
			RetryDelayMs: u64Or(msg, "retry_delay_ms", 0),
			Error:        errText,
		})
	case "status":
		// The CLI repeats "compacting" during a long compaction. Any other
		// status ends it, also when it failed.
		t.setCompacting(strOr(msg, "status", "") == "compacting")
	case "compact_boundary":
		t.setCompacting(false)
		if metadata, ok := compactMetadataFromSystemMessage(msg); ok {
			t.emit(eventCompacted, compactedEvent{SessionID: t.sessionID, WorktreeID: t.worktreeID, Metadata: metadata})
		}
	}
}

func (t *tail) setCompacting(active bool) {
	if t.compacting == active {
		return
	}
	t.compacting = active
	backend.NewEvents(t.rt, t.sessionID, t.worktreeID).Compacting(active)
}

// expireMonitors disarms Monitors whose declared timeout (+5s grace) passed.
// The end of a host-backed run is the host's decision, and the CLI reports
// the end of each Monitor there.
func (t *tail) expireMonitors() {
	if len(t.armedMonitors) == 0 || t.hostBacked {
		return
	}
	now := time.Now()
	for _, id := range append([]string(nil), t.monitorOrder...) {
		arm := t.armedMonitors[id]
		if now.Sub(arm.armedAt) > time.Duration(arm.timeoutMs+5_000)*time.Millisecond {
			t.disarmMonitor(id)
			t.toolEvent(id, "monitor_done", value(map[string]any{"status": "timeout"}))
		}
	}
	if t.sawFinalResult && len(t.armedMonitors) == 0 {
		t.completed = true
	}
}

// drainMonitors ends every still-armed Monitor so the UI flips its status
// pill away from "armed".
func (t *tail) drainMonitors() {
	status := "done"
	if t.userCancelled || t.resp.cancelled {
		status = "error"
	}
	for _, id := range append([]string(nil), t.monitorOrder...) {
		t.disarmMonitor(id)
		t.toolEvent(id, "monitor_done", value(map[string]any{"status": status}))
	}
}

func compactMetadataFromSystemMessage(msg any) (model.CompactMetadata, bool) {
	raw := field(msg, "compact_metadata")
	if raw == nil {
		raw = field(msg, "compactMetadata")
	}
	if raw == nil {
		return model.CompactMetadata{}, false
	}
	var metadata model.CompactMetadata
	if err := value(raw).Decode(&metadata); err != nil {
		return model.CompactMetadata{}, false
	}
	return metadata, true
}

func streamEventToolUse(msg any) (streamToolUse, bool) {
	event := field(msg, "event")
	if strOr(event, "type", "") != "content_block_start" {
		return streamToolUse{}, false
	}
	block := field(event, "content_block")
	if strOr(block, "type", "") != "tool_use" {
		return streamToolUse{}, false
	}
	index, ok := asU64(field(event, "index"))
	if !ok {
		return streamToolUse{}, false
	}
	id, ok := str(block, "id")
	if !ok {
		return streamToolUse{}, false
	}
	name, ok := str(block, "name")
	if !ok {
		return streamToolUse{}, false
	}
	return streamToolUse{index: int(index), id: id, name: name, input: field(block, "input")}, true
}

func streamEventInputDelta(msg any) (int, string, bool) {
	event := field(msg, "event")
	if strOr(event, "type", "") != "content_block_delta" {
		return 0, "", false
	}
	index, ok := asU64(field(event, "index"))
	if !ok {
		return 0, "", false
	}
	delta := field(event, "delta")
	if strOr(delta, "type", "") != "input_json_delta" {
		return 0, "", false
	}
	partial, ok := str(delta, "partial_json")
	if !ok {
		return 0, "", false
	}
	return int(index), partial, true
}

// streamedToolInput is the complete tool input from streamed
// input_json_delta chunks, or false while the JSON is incomplete. The CLI
// sends an empty first delta after a content_block_start with input {}; that
// is not a finished input.
func streamedToolInput(startInput any, buf string) (any, bool) {
	if strings.TrimSpace(buf) == "" {
		if obj, ok := startInput.(map[string]any); ok && len(obj) > 0 {
			return startInput, true
		}
		return nil, false
	}
	return parseLine(buf)
}

// noteContext records the prompt size of one API call.
func (r *response) noteContext(message any) {
	if tokens, model := store.ClaudeCallContext(message); tokens > 0 {
		r.contextTokens, r.contextModel = tokens, model
	}
}

// restoresSessionCost reports whether this CLI version starts a resumed
// session at the cost of its earlier runs (2.1.277 and later).
func restoresSessionCost(version string) bool {
	var major, minor, patch int
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); err != nil {
		return false
	}
	return slices.Compare([]int{major, minor, patch}, []int{2, 1, 277}) >= 0
}

// addResultUsage adds one result's usage object to the run total. The token
// counts cover one turn, but total_cost_usd is a running total, so the latest
// one replaces the others. A crashed CLI can report 0: that keeps the last one.
func addResultUsage(total *model.UsageData, usage, cost any) *model.UsageData {
	if total == nil {
		total = &model.UsageData{}
	}
	total.InputTokens += u64Or(usage, "input_tokens", 0)
	total.OutputTokens += u64Or(usage, "output_tokens", 0)
	total.CacheReadInputTokens += u64Or(usage, "cache_read_input_tokens", 0)
	total.CacheCreationInputTokens += u64Or(usage, "cache_creation_input_tokens", 0)
	if c, ok := asF64(cost); ok && (c > 0 || total.CostUSD == nil) {
		f := model.F64(c)
		total.CostUSD = &f
	}
	return total
}

// assistantAPIErrorText is the error of the synthetic assistant message the
// CLI emits when the API call fails (auth, billing, rate limit). It has a
// top-level "error" code.
func assistantAPIErrorText(msg any) (string, bool) {
	code, ok := str(msg, "error")
	if !ok {
		return "", false
	}
	if _, sub := str(msg, "parent_tool_use_id"); sub {
		return "", false
	}
	var texts []string
	for _, b := range array(field(msg, "message"), "content") {
		if strOr(b, "type", "") != "text" {
			continue
		}
		if text, ok := str(b, "text"); ok {
			texts = append(texts, text)
		}
	}
	text := strings.TrimSpace(strings.Join(texts, "\n"))
	if text == "" {
		return "Claude API error: " + code, true
	}
	return text, true
}

// resultErrorText is the error of a result with is_error true.
func resultErrorText(msg any) (string, bool) {
	if b, ok := field(msg, "is_error").(bool); !ok || !b {
		return "", false
	}
	if result, ok := str(msg, "result"); ok {
		if r := strings.TrimSpace(result); r != "" {
			return r, true
		}
	}
	var errs []string
	for _, e := range array(msg, "errors") {
		if s, ok := e.(string); ok {
			errs = append(errs, s)
		}
	}
	if joined := strings.TrimSpace(strings.Join(errs, "\n")); joined != "" {
		return joined, true
	}
	return "Claude CLI failed: " + strOr(msg, "subtype", "error"), true
}
