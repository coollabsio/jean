package store

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// reconcileCompletedRunningRuns completes Running runs whose log has a
// result line and restores the provider session id from the log, so a turn
// that finished while metadata was not written keeps its context.
func reconcileCompletedRunningRuns(m *model.SessionMetadata, endedAt uint64, hasResult func(string) bool, extractSessionID func(string) *string) bool {
	reconciled := false
	claude, kimi, muse, devin, kiro, copilot := clonePtr(m.ClaudeSessionID), clonePtr(m.KimiSessionID), clonePtr(m.MuseSessionID), clonePtr(m.DevinSessionID), clonePtr(m.KiroSessionID), clonePtr(m.CopilotSessionID)
	for i := range m.Runs {
		run := &m.Runs[i]
		if run.Status != model.RunRunning || !hasResult(run.RunID) {
			continue
		}
		run.Status = model.RunCompleted
		run.EndedAt = core.Ptr(endedAt)
		run.Recovered = true
		if run.AssistantMessageID == nil {
			run.AssistantMessageID = core.Ptr(core.NewUUID())
		}
		var field **string
		var latest **string
		switch {
		case runUsesDevinHistoryParser(m.Backend, run):
			field, latest = &run.DevinSessionID, &devin
		case runUsesKiroHistoryParser(m.Backend, run):
			field, latest = &run.KiroSessionID, &kiro
		case runUsesCopilotHistoryParser(m.Backend, run):
			field, latest = &run.CopilotSessionID, &copilot
		case runBackendOr(run, m.Backend) == model.BackendKimi:
			field, latest = &run.KimiSessionID, &kimi
		case runBackendOr(run, m.Backend) == model.BackendMuse:
			field, latest = &run.MuseSessionID, &muse
		default:
			field, latest = &run.ClaudeSessionID, &claude
		}
		if *field == nil {
			*field = extractSessionID(run.RunID)
		}
		if *field != nil {
			*latest = clonePtr(*field)
		}
		reconciled = true
	}
	if reconciled {
		m.ClaudeSessionID, m.KimiSessionID, m.MuseSessionID, m.DevinSessionID, m.KiroSessionID, m.CopilotSessionID = claude, kimi, muse, devin, kiro, copilot
		m.IsReviewing = false
		if m.StatusOverride != nil && *m.StatusOverride == "review" {
			m.StatusOverride = nil
		}
	}
	return reconciled
}

// markOrphanedRunningRunsCrashed crashes Running runs without a live
// process. The caller makes sure the session is not actively managed.
func markOrphanedRunningRunsCrashed(m *model.SessionMetadata, endedAt uint64, isAlive func(uint32) bool) bool {
	changed := false
	for i := range m.Runs {
		run := &m.Runs[i]
		if run.Status != model.RunRunning || (run.PID != nil && isAlive(*run.PID)) {
			continue
		}
		log.Printf("Marking orphaned Running run %s as crashed (pid: %v)", run.RunID, optU32(run.PID))
		run.Status = model.RunCrashed
		if run.EndedAt == nil {
			run.EndedAt = core.Ptr(endedAt)
		}
		run.Recovered = true
		if run.AssistantMessageID == nil {
			run.AssistantMessageID = core.Ptr(core.NewUUID())
		}
		changed = true
	}
	return changed
}

func optU32(p *uint32) any {
	if p == nil {
		return "None"
	}
	return *p
}

// FinishOrphanedRuns settles the stale Running and Resumable runs of a
// session with no managed process (orphaned by a Jean crash): runs with a
// result line complete, the rest are cancelled.
func FinishOrphanedRuns(rt *core.Runtime, sessionID string) (bool, error) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return false, err
	}
	now := core.NowSecs()
	changed := reconcileCompletedRunningRuns(metadata, now,
		func(id string) bool { return JSONLHasResultLine(rt, sessionID, id) },
		func(id string) *string { return ExtractSessionIDFromJSONL(rt, sessionID, id) })
	for i := range metadata.Runs {
		run := &metadata.Runs[i]
		if !unfinished(run) {
			continue
		}
		run.Status = model.RunCancelled
		run.Cancelled = true
		if run.EndedAt == nil {
			run.EndedAt = core.Ptr(now)
		}
		run.Recovered = true
		if run.AssistantMessageID == nil {
			run.AssistantMessageID = core.Ptr(core.NewUUID())
		}
		changed = true
	}
	if changed {
		if err := SaveMetadata(rt, metadata); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// MarkRunningRunCancelled cancels the session's Running runs at once, when
// the user cancels. The placeholder assistant id "pending-{run_id}" keeps
// the run from reading as undo-send until the run writer's own cancel writes
// the real id (or none).
func MarkRunningRunCancelled(rt *core.Runtime, sessionID string) error {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return err
	}
	now := core.NowSecs()
	modified := false
	for i := range metadata.Runs {
		run := &metadata.Runs[i]
		if run.Status == model.RunRunning {
			run.Status = model.RunCancelled
			run.EndedAt = core.Ptr(now)
			run.Cancelled = true
			run.AssistantMessageID = core.Ptr("pending-" + run.RunID)
			modified = true
		}
	}
	if modified {
		return SaveMetadata(rt, metadata)
	}
	return nil
}

// PersistPartialCancelledContent appends to the latest cancelled run's log
// whatever the frontend showed that the log is missing, so partial output
// survives a reload.
func PersistPartialCancelledContent(rt *core.Runtime, sessionID, content string, toolCalls []model.ToolCall, blocks []model.ContentBlock) error {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return errors.New("No metadata for session")
	}
	var run *model.RunEntry
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		if metadata.Runs[i].Status == model.RunCancelled {
			run = &metadata.Runs[i]
			break
		}
	}
	if run == nil {
		return errors.New("No cancelled run found")
	}
	path, err := RunLogPath(rt, sessionID, run.RunID)
	if err != nil {
		return err
	}
	existing, _ := ReadRunLog(rt, sessionID, run.RunID)
	missing := missingCancelledContentLines(existing, content, toolCalls, blocks)
	if len(missing) == 0 {
		return nil
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o666)
	if err != nil {
		return fmt.Errorf("Failed to open run log for partial content: %v", err)
	}
	defer file.Close()
	for _, line := range missing {
		if _, err := file.WriteString(line + "\n"); err != nil {
			return fmt.Errorf("Failed to write partial content: %v", err)
		}
	}
	return nil
}

// missingCancelledContentLines returns the JSONL lines to append so the
// cancelled run's log holds everything the frontend showed. The frontend's
// view is authoritative: backend writes can lag (web access), and older
// Claude hosts wrote a steer only when the CLI consumed it. Only what the
// disk lacks is returned; ParseRunToMessage accumulates across lines, so
// appending never duplicates.
func missingCancelledContentLines(existingLines []string, content string, toolCalls []model.ToolCall, blocks []model.ContentBlock) []string {
	existingToolUses := map[string]bool{}
	existingResults := map[string]bool{}
	existingSteers := map[string]int{} // the same text can be steered twice
	existingHasText := false
	for _, line := range existingLines {
		msg, ok := parseLine(line)
		if !ok {
			continue
		}
		msgType := jsonStrOr(msg, "type", "")
		if msgType == "steered_user_message" {
			if text, ok := jsonStr(msg, "text"); ok {
				existingSteers[text]++
			}
			continue
		}
		items, ok := jsonArr(jsonField(msg, "message"), "content")
		if !ok {
			continue
		}
		for _, block := range items {
			switch blockType := jsonStrOr(block, "type", ""); {
			case msgType == "assistant" && blockType == "tool_use":
				if id, ok := jsonStr(block, "id"); ok {
					existingToolUses[id] = true
				}
			case msgType == "assistant" && blockType == "text":
				text := jsonStrOr(block, "text", "")
				if strings.TrimSpace(text) != "" && !model.IsClaudeCompactionSummaryText(text) {
					existingHasText = true
				}
			case msgType == "user" && blockType == "tool_result":
				if id, ok := jsonStr(block, "tool_use_id"); ok {
					existingResults[id] = true
				}
			}
		}
	}

	needsText := !existingHasText && strings.TrimSpace(content) != "" && !model.IsClaudeCompactionSummaryText(content)
	var lines []string
	// Blocks of the next synthetic assistant line, flushed before each
	// missing steer so the steer keeps its place in the stream.
	pending := []any{}
	hasNew := false
	wroteText := !needsText
	flush := func() {
		if hasNew {
			lines = append(lines, compactLine(map[string]any{
				"type":    "assistant",
				"message": map[string]any{"content": pending},
			}))
		}
		pending = []any{}
		hasNew = false
	}
	toolUse := func(id, name string, input model.Value) map[string]any {
		return map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}
	}
	inBlocks := func(id string) bool {
		for _, b := range blocks {
			if b.Type == model.BlockToolUse && b.ToolCallID == id {
				return true
			}
		}
		return false
	}

	for _, b := range blocks {
		switch b.Type {
		case model.BlockText:
			if !wroteText && strings.TrimSpace(b.Text) != "" && !model.IsClaudeCompactionSummaryText(b.Text) {
				pending = append(pending, map[string]any{"type": "text", "text": b.Text})
				wroteText, hasNew = true, true
			}
		case model.BlockToolUse:
			if existingToolUses[b.ToolCallID] {
				continue
			}
			name, input := "", model.Value("null")
			for i := range toolCalls {
				if toolCalls[i].ID == b.ToolCallID {
					name, input = toolCalls[i].Name, toolCalls[i].Input
					break
				}
			}
			pending = append(pending, toolUse(b.ToolCallID, name, input))
			hasNew = true
		case model.BlockThinking:
			// Rides along with new content only, so a cancel with nothing
			// else missing does not duplicate thinking already on disk.
			pending = append(pending, map[string]any{"type": "thinking", "thinking": b.Thinking})
		case model.BlockUserInput:
			if existingSteers[b.Text] > 0 {
				existingSteers[b.Text]--
				continue
			}
			flush()
			lines = append(lines, compactLine(map[string]any{"type": "steered_user_message", "text": b.Text}))
		}
	}
	// Tool calls the payload has no ToolUse block for.
	for _, tc := range toolCalls {
		if existingToolUses[tc.ID] || inBlocks(tc.ID) {
			continue
		}
		pending = append(pending, toolUse(tc.ID, tc.Name, tc.Input))
		hasNew = true
	}
	// Text the disk needs but no Text block carried (a text-only payload).
	if !wroteText {
		pending = append(pending, map[string]any{"type": "text", "text": content})
		hasNew = true
	}
	flush()
	// Tool results the disk lacks, as user lines ParseRunToMessage attaches.
	for _, tc := range toolCalls {
		if tc.Output == nil || existingResults[tc.ID] {
			continue
		}
		lines = append(lines, compactLine(map[string]any{
			"type": "user",
			"message": map[string]any{"content": []any{map[string]any{
				"type": "tool_result", "tool_use_id": tc.ID, "content": *tc.Output,
			}}},
		}))
	}
	return lines
}

// RecoveredRun is a run that startup recovery settled or found resumable.
type RecoveredRun struct {
	SessionID   string `json:"session_id"`
	WorktreeID  string `json:"worktree_id"`
	RunID       string `json:"run_id"`
	UserMessage string `json:"user_message"`
	// Resumable: the process (or provider turn) still runs and can be
	// re-attached.
	Resumable     bool    `json:"resumable"`
	ExecutionMode *string `json:"execution_mode"`
	// StartedAt (Unix seconds) restores the elapsed time on reload.
	StartedAt uint64 `json:"started_at"`
}

// RecoverIncompleteRuns repairs the runs a crash left unfinished and finds
// the ones whose detached process still runs, across the sessions the
// run-state index marks unfinished. Blocking.
func RecoverIncompleteRuns(rt *core.Runtime) ([]RecoveredRun, error) {
	unfinishedIDs, err := UnfinishedSessionIDs(rt)
	if err != nil {
		return nil, err
	}
	return RecoverIncompleteRunsFor(rt, unfinishedIDs), nil
}

// RecoverIncompleteRunsFor is RecoverIncompleteRuns for the given sessions.
// Idempotent. Sessions the registry manages are skipped, and the check is
// repeated under the metadata lock: a resume tail that finished between an
// unlocked read and the write would otherwise be overwritten as crashed.
func RecoverIncompleteRunsFor(rt *core.Runtime, sessionIDs []string) []RecoveredRun {
	var recovered []RecoveredRun
	for _, sessionID := range sessionIDs {
		// A managed session is being tailed; marking it Resumable would
		// start a second tail that duplicates every event.
		if registry.IsSessionActivelyManaged(sessionID) {
			continue
		}
		// Cheap unlocked pre-check, so sessions with nothing to repair are
		// not rewritten.
		metadata, err := LoadMetadata(rt, sessionID)
		if err != nil {
			log.Printf("Skipping run recovery for session %s: %v", sessionID, err)
			continue
		}
		if metadata == nil || !hasUnfinishedRun(metadata) {
			continue
		}
		var runs []RecoveredRun
		err = WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
			if !registry.IsSessionActivelyManaged(sessionID) {
				runs = repairSessionRuns(rt, sessionID, m)
			}
		})
		if err != nil {
			log.Printf("Failed to save recovered runs for session %s: %v", sessionID, err)
			continue
		}
		recovered = append(recovered, runs...)
	}
	return recovered
}

func hasUnfinishedRun(m *model.SessionMetadata) bool {
	for i := range m.Runs {
		if unfinished(&m.Runs[i]) {
			return true
		}
	}
	return false
}

// repairSessionRuns settles every unfinished run of one session; the caller
// holds the metadata lock.
func repairSessionRuns(rt *core.Runtime, sessionID string, m *model.SessionMetadata) []RecoveredRun {
	var recovered []RecoveredRun
	report := func(run *model.RunEntry, resumable bool) {
		recovered = append(recovered, RecoveredRun{
			SessionID: sessionID, WorktreeID: m.WorktreeID, RunID: run.RunID,
			UserMessage: run.UserMessage, Resumable: resumable,
			ExecutionMode: clonePtr(run.ExecutionMode), StartedAt: run.StartedAt,
		})
	}
	for i := range m.Runs {
		run := &m.Runs[i]
		// Resumable too: a previous recovery that never completed.
		if !unfinished(run) {
			continue
		}
		alive := run.PID != nil && platform.IsProcessAlive(int(*run.PID))
		if runCanResumeProcess(m.Backend, run, alive) {
			run.Status = model.RunResumable
			report(run, true)
			continue
		}
		// A Grok cancel marker (type result with cancelled true) is not a
		// success: keep the partial reply and mark the run cancelled.
		completed := JSONLHasResultLine(rt, sessionID, run.RunID)
		cancelledResult := !completed && JSONLHasCancelledResultLine(rt, sessionID, run.RunID)
		switch {
		case completed:
			run.Status = model.RunCompleted
			m.IsReviewing = false
			if m.StatusOverride != nil && *m.StatusOverride == "review" {
				m.StatusOverride = nil
			}
			// Keep the provider context of a turn that completed while Jean
			// was closed.
			if sid := ExtractSessionIDFromJSONL(rt, sessionID, run.RunID); sid != nil {
				switch {
				case runUsesDevinHistoryParser(m.Backend, run):
					run.DevinSessionID, m.DevinSessionID = clonePtr(sid), clonePtr(sid)
				case runUsesKiroHistoryParser(m.Backend, run):
					run.KiroSessionID, m.KiroSessionID = clonePtr(sid), clonePtr(sid)
				case runUsesCopilotHistoryParser(m.Backend, run):
					run.CopilotSessionID, m.CopilotSessionID = clonePtr(sid), clonePtr(sid)
				case runBackendOr(run, m.Backend) == model.BackendKimi:
					run.KimiSessionID, m.KimiSessionID = clonePtr(sid), clonePtr(sid)
				case runBackendOr(run, m.Backend) == model.BackendMuse:
					run.MuseSessionID, m.MuseSessionID = clonePtr(sid), clonePtr(sid)
				case run.ClaudeSessionID == nil:
					run.ClaudeSessionID, m.ClaudeSessionID = clonePtr(sid), clonePtr(sid)
				}
			}
		case run.OpencodeTurn != nil && runtime.GOOS != "windows":
			// The OpenCode server runs the turn and outlives Jean on Unix;
			// resume_session re-attaches to it.
			run.Status = model.RunResumable
			report(run, true)
			continue
		case run.CodexThreadID != nil:
			// The Codex app-server persists threads, so thread/resume works
			// even after a Jean crash.
			run.Status = model.RunResumable
			report(run, true)
			continue
		case cancelledResult:
			run.Status = model.RunCancelled
			run.Cancelled = true
		default:
			run.Status = model.RunCrashed
		}
		if run.EndedAt == nil {
			run.EndedAt = core.Ptr(core.NowSecs())
		}
		run.Recovered = true
		if run.AssistantMessageID == nil {
			run.AssistantMessageID = core.Ptr(core.NewUUID())
		}
		report(run, false)
	}
	return recovered
}

// HasIncompleteOpencodeTurns reports an unfinished OpenCode turn in any
// session; while one exists, Jean keeps the OpenCode server running across a
// restart.
func HasIncompleteOpencodeTurns(rt *core.Runtime) bool {
	ids, err := UnfinishedSessionIDs(rt)
	if err != nil {
		return false
	}
	for _, id := range ids {
		metadata, err := LoadMetadata(rt, id)
		if err != nil || metadata == nil {
			continue
		}
		for i := range metadata.Runs {
			if metadata.Runs[i].OpencodeTurn != nil && unfinished(&metadata.Runs[i]) {
				return true
			}
		}
	}
	return false
}

// tailWindow is how much of a run log's end the result checks read.
const tailWindow = 8192

func openRunLog(rt *core.Runtime, sessionID, runID string) (*os.File, int64, bool) {
	dir, err := SessionDir(rt, sessionID)
	if err != nil {
		return nil, 0, false
	}
	file, err := os.Open(filepath.Join(dir, runID+".jsonl"))
	if err != nil {
		return nil, 0, false
	}
	var size int64
	if info, err := file.Stat(); err == nil {
		size = info.Size()
	}
	return file, size, true
}

// tailLines reads the lines of the last tailWindow bytes (the first may be
// partial).
func tailLines(file *os.File, size int64) []logLine {
	if _, err := file.Seek(-min(size, tailWindow), io.SeekEnd); err != nil {
		_, _ = file.Seek(0, io.SeekStart)
	}
	lines, _ := readLogLines(file, 0)
	return lines
}

// mapWhileOK returns the lines up to the first one that is not valid UTF-8.
func mapWhileOK(lines []logLine) []string {
	var out []string
	for _, l := range lines {
		if !l.ok {
			break
		}
		out = append(out, l.text)
	}
	return out
}

// JSONLHasResultLine reports whether a run's log ends with a successful
// "type":"result" line, i.e. the CLI completed rather than crashed.
// Host-backed Claude runs also need the host exit marker: a pending steer
// can start another turn after a result.
func JSONLHasResultLine(rt *core.Runtime, sessionID, runID string) bool {
	file, size, ok := openRunLog(rt, sessionID, runID)
	if !ok {
		return false
	}
	defer file.Close()
	// The host writes its start marker right after the _run_meta header.
	hostBacked := false
	head, _ := readLogLines(file, 2)
	for _, line := range mapWhileOK(head) {
		if ClaudeHostMarkerType(line) == ClaudeHostStartType {
			hostBacked = true
		}
	}
	return jsonlTailShowsCompletion(mapWhileOK(tailLines(file, size)), hostBacked)
}

func jsonlTailShowsCompletion(lines []string, hostBacked bool) bool {
	// Error wins over result: legacy Grok ACP hosts wrote both, and those
	// salvaged as completed were empty "not captured" runs (#580). A
	// cancelled result is no success either.
	hasResult, hasError, hostExited := false, false, false
	for _, line := range lines {
		if JSONLLineIsCancelledResult(line) {
			continue
		}
		if ClaudeHostMarkerType(line) == ClaudeHostExitType {
			hostExited = true
			continue
		}
		// Compact JSON has no space after ':'.
		if strings.Contains(line, `"type":"error"`) {
			hasError = true
		}
		if strings.Contains(line, `"type":"result"`) {
			hasResult = true
		}
	}
	return hasResult && !hasError && (hostExited || !hostBacked)
}

// JSONLHasCancelledResultLine reports a run log that ends in a Grok/Kimi
// cancel marker rather than success.
func JSONLHasCancelledResultLine(rt *core.Runtime, sessionID, runID string) bool {
	file, size, ok := openRunLog(rt, sessionID, runID)
	if !ok {
		return false
	}
	defer file.Close()
	sawCancelled, sawSuccess := false, false
	for _, l := range tailLines(file, size) {
		if !l.ok {
			continue // lines().flatten() skips unreadable lines
		}
		if JSONLLineIsCancelledResult(l.text) {
			sawCancelled = true
		} else if strings.Contains(l.text, `"type":"result"`) {
			sawSuccess = true
		}
	}
	return sawCancelled && !sawSuccess
}

// JSONLLineIsCancelledResult reports a result line marked cancelled, compact
// or pretty.
func JSONLLineIsCancelledResult(line string) bool {
	if !strings.Contains(line, `"type":"result"`) && !strings.Contains(line, `"type": "result"`) {
		return false
	}
	return strings.Contains(line, `"cancelled":true`) || strings.Contains(line, `"cancelled": true`) ||
		strings.Contains(line, `"canceled":true`) || strings.Contains(line, `"canceled": true`)
}

// ExtractSessionIDFromJSONL is the provider session id of a run: the last
// non-empty "session_id" in the last 8 KiB of its log, ignoring Jean's own
// header.
func ExtractSessionIDFromJSONL(rt *core.Runtime, sessionID, runID string) *string {
	file, size, ok := openRunLog(rt, sessionID, runID)
	if !ok {
		return nil
	}
	defer file.Close()
	return lastBackendSessionID(mapWhileOK(tailLines(file, size)))
}

func lastBackendSessionID(lines []string) *string {
	var last *string
	for _, line := range lines {
		v, ok := parseLine(line)
		if !ok || jsonHas(v, "_run_meta") {
			continue // the header carries Jean's session id, not a resume id
		}
		if sid, ok := jsonStr(v, "session_id"); ok && sid != "" {
			last = core.Ptr(sid)
		}
	}
	return last
}

// FindIncompleteRuns returns the session's Running runs.
func FindIncompleteRuns(rt *core.Runtime, sessionID string) ([]model.RunEntry, error) {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return nil, err
	}
	var out []model.RunEntry
	for _, run := range metadata.Runs {
		if run.Status == model.RunRunning {
			out = append(out, run)
		}
	}
	return out, nil
}

// MarkRunAsCrashed marks one run crashed and recovered.
func MarkRunAsCrashed(rt *core.Runtime, sessionID, runID string) error {
	metadata, err := LoadMetadata(rt, sessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("Metadata not found for session: %s", sessionID)
	}
	if run := metadata.FindRun(runID); run != nil {
		run.Status = model.RunCrashed
		run.EndedAt = core.Ptr(core.NowSecs())
		run.Recovered = true
		run.AssistantMessageID = core.Ptr(core.NewUUID())
	}
	return SaveMetadata(rt, metadata)
}

// ClaudeHostExited reports whether the host finished writing the run log.
func ClaudeHostExited(rt *core.Runtime, sessionID, runID string) bool {
	file, size, ok := openRunLog(rt, sessionID, runID)
	if !ok {
		return false
	}
	defer file.Close()
	for _, line := range tailLines(file, size) {
		if line.ok && ClaudeHostMarkerType(line.text) == ClaudeHostExitType {
			return true
		}
	}
	return false
}
