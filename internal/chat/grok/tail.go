package grok

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// grokEvents emits one session's Grok chat events. Grok's chat:chunk has no
// run_id and its chat:done carries the final content. Grok word fragments
// arrive at a high rate, so text goes through a chunk coalescer. Safe for
// concurrent use.
type grokEvents struct {
	rt        *core.Runtime
	events    backend.Events
	sessionID string
	worktree  string
	coalescer *proc.ChunkCoalescer
}

func newGrokEvents(rt *core.Runtime, sessionID, worktreeID string) *grokEvents {
	return &grokEvents{rt: rt, events: backend.NewEvents(rt, sessionID, worktreeID), sessionID: sessionID, worktree: worktreeID, coalescer: proc.NewChunkCoalescer()}
}

// chunkRaw emits text now (emit_chunk_raw); "" is skipped.
func (e *grokEvents) chunkRaw(text string) {
	if text != "" {
		e.events.Chunk(text, "")
	}
}

// pushChunk buffers a delta and emits a batch once the window elapsed.
func (e *grokEvents) pushChunk(text string) { e.chunkRaw(e.coalescer.Push(text)) }

// flushChunks emits buffered text; call it before any other event.
func (e *grokEvents) flushChunks() { e.chunkRaw(e.coalescer.Flush()) }

// toolUse is emit_tool_use: chat:tool_use then chat:tool_block.
func (e *grokEvents) toolUse(tool parsedToolCall) {
	e.events.ToolUse(tool.ID, tool.Name, toValue(tool.Input), "")
	e.events.ToolBlock(tool.ID)
}

func (e *grokEvents) toolResult(toolUseID, output string) {
	e.events.ToolResult(toolUseID, output, nil)
}

// grokDoneEvent is Grok's chat:done: the final content is authoritative so
// the UI can replace a space-glued streaming accumulation. Rust builds it
// with json! (sorted keys).
type grokDoneEvent struct {
	Content        *string `json:"content"`
	SessionID      string  `json:"session_id"`
	WaitingForPlan bool    `json:"waiting_for_plan"`
	WorktreeID     string  `json:"worktree_id"`
}

// done is emit_done; finalContent "" is None (content: null).
func (e *grokEvents) done(waitingForPlan bool, finalContent string) {
	var content *string
	if finalContent != "" {
		content = &finalContent
	}
	if err := e.rt.Emit(backend.EventDone, grokDoneEvent{Content: content, SessionID: e.sessionID, WaitingForPlan: waitingForPlan, WorktreeID: e.worktree}); err != nil {
		log.Printf("Failed to emit chat:done event: %v", err)
	}
}

func (e *grokEvents) error(message string) { e.events.Error(message) }

// Tail timeouts (Rust: 120 s before any output, 2 s after the host died,
// 400/200 ms of quiet after a cancel marker).
var (
	startupTimeout     = 120 * time.Second
	deadProcessTimeout = 2 * time.Second
	cancelQuiet        = 400 * time.Millisecond
	cancelQuietExtend  = 200 * time.Millisecond
)

// tailGrokOutput follows the host's run log until its result marker, an
// error marker, or the host's death, emitting chat events per line. It
// emits chat:done unless the turn was cancelled; on an error marker it
// returns the formatted error. Rust: tail_grok_output.
func tailGrokOutput(rt *core.Runtime, sessionID, worktreeID, outputFile string, pid int) (*grokResponse, error) {
	tailer, err := proc.NewTailerFromStart(outputFile)
	if err != nil {
		return nil, err
	}
	defer tailer.Close()
	runID := backend.RunIDFromOutputFile(outputFile)
	events := newGrokEvents(rt, sessionID, worktreeID)
	response := &grokResponse{}
	startedAt := time.Now()
	lastOutputAt := time.Now()
	receivedOutput, completed, deadCancelled, userCancelled := false, false, false, false
	// After the cancel marker, keep reading until the host goes quiet so text
	// Grok emits while winding down is part of this turn.
	var cancelQuietDeadline time.Time
	knownToolOutputs := map[string]*string{}
	// Lines are parsed one by one, so the message-boundary state lives here.
	textResumes := false

	for {
		lines, err := tailer.Poll()
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			value, isJSON := decodeJSON(line)
			if object, ok := value.(map[string]any); isJSON && ok {
				handled, err := acp.HandleLogEvent(rt, sessionID, worktreeID, runID, object)
				if err != nil {
					return nil, err
				}
				if handled {
					continue
				}
			}
			resumed := textResumes
			if kind, ok := getString(value, "params", "update", "sessionUpdate"); isJSON && ok {
				textResumes = kind != "agent_message_chunk"
			}
			if strings.TrimSpace(line) == "" {
				continue
			}

			// Fatal host error marker: fail now, never emit chat:done for an
			// empty "completed" run (#580).
			if grokLineIsErrorMarker(line) {
				events.flushChunks()
				raw := "Grok ACP host failed"
				if marker, ok := decodeJSON(strings.TrimSpace(line)); ok {
					if sid, ok := getString(marker, "session_id"); ok && sid != "" {
						response.SessionID = sid
					}
					if errValue, ok := lookup(marker, "error"); ok {
						raw = extractGrokErrorMessage(errValue)
					}
				}
				message := formatGrokUserError(raw)
				log.Printf("[Grok tail] host error session=%s: %s", sessionID, message)
				return nil, errors.New(message)
			}

			if grokLineIsCompletionResult(line) {
				if grokResultMarkerIsCancelled(line) {
					userCancelled = true
					cancelQuietDeadline = time.Now().Add(cancelQuiet)
				} else {
					completed = true
				}
			}

			sessionHint := response.SessionID
			partial, err := parseGrokStream(strings.NewReader(line), sessionHint, streamCallbacks{})
			if err != nil {
				logDebug("[Grok tail] skipped line parse error: %v", err)
			} else {
				mergeTailLine(response, partial, resumed, events, knownToolOutputs)
			}
			receivedOutput = true
			lastOutputAt = time.Now()
		}

		if deadline, ok := events.coalescer.Deadline(); ok && !time.Now().Before(deadline) {
			events.flushChunks()
		}
		if !cancelQuietDeadline.IsZero() {
			if len(lines) > 0 {
				cancelQuietDeadline = time.Now().Add(cancelQuietExtend)
			} else if !time.Now().Before(cancelQuietDeadline) {
				completed = true
			}
		}
		if completed {
			break
		}
		if !platform.IsProcessAlive(pid) {
			if !receivedOutput && time.Since(startedAt) > startupTimeout ||
				receivedOutput && time.Since(lastOutputAt) > deadProcessTimeout {
				deadCancelled = true
				break
			}
		}
		sleepFor := proc.NextPollInterval(len(lines) > 0, time.Since(lastOutputAt))
		if deadline, ok := events.coalescer.Deadline(); ok {
			sleepFor = min(sleepFor, max(time.Until(deadline), 0))
		}
		if !cancelQuietDeadline.IsZero() {
			sleepFor = min(sleepFor, max(time.Until(cancelQuietDeadline), 0))
		}
		time.Sleep(sleepFor)
	}

	events.flushChunks()
	response.Cancelled = userCancelled || (deadCancelled && !completed)
	response.Content = strings.TrimSpace(response.Content)
	// Legacy logs may hold type:error followed by type:result; the error wins.
	if response.Error != nil {
		message := formatGrokUserError(*response.Error)
		response.Error = nil
		log.Printf("[Grok tail] turn ended with error session=%s: %s", sessionID, message)
		return nil, errors.New(message)
	}
	if !response.Cancelled {
		// Plan-mode injection happens in Run after the tail.
		events.done(false, response.Content)
	}
	return response, nil
}

// mergeTailLine folds one parsed host line into the turn and emits its
// events. Rust: the per-line body of tail_grok_output.
func mergeTailLine(response, partial *grokResponse, resumed bool, events *grokEvents, knownToolOutputs map[string]*string) {
	if partial.SessionID != "" {
		response.SessionID = partial.SessionID
	}
	if partial.Usage != nil {
		response.Usage = partial.Usage
	}
	if partial.Error != nil {
		response.Error = partial.Error
	}
	// Keep mid-turn steered prompts in block order; the live UI got
	// chat:steered from the steer itself.
	for _, block := range partial.ContentBlocks {
		if block.Type == model.BlockUserInput {
			response.ContentBlocks = append(response.ContentBlocks, model.UserInputBlock(block.Text))
		}
	}
	if partial.Content != "" {
		text := joinResumedText(response.Content, partial.Content, resumed)
		response.Content += text
		pushTextBlock(&response.ContentBlocks, text)
		events.pushChunk(text)
	}
	for _, tool := range partial.ToolCalls {
		parsed := parsedToolCall{ID: tool.ID, Name: tool.Name, Input: tool.Input.Any()}
		previous, known := knownToolOutputs[tool.ID]
		if known && equalOutputs(tool.Output, previous) {
			continue
		}
		// Flush text before tool events so UI order is stable.
		events.flushChunks()
		upsertToolCall(&response.ToolCalls, parsed)
		ensureToolUse(&response.ContentBlocks, tool.ID)
		if !known || tool.Output == nil {
			// New, or updated input without a result: refresh the tool UI.
			events.toolUse(parsed)
		}
		if tool.Output != nil {
			setToolResult(response.ToolCalls, tool.ID, *tool.Output)
			events.toolResult(tool.ID, *tool.Output)
		}
		knownToolOutputs[tool.ID] = tool.Output
	}
}

func equalOutputs(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// parseGrokRunToMessage rebuilds a Grok run's assistant message from its run
// log; a host-recorded failure becomes visible text. Rust:
// parse_grok_run_to_message.
func parseGrokRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	response, err := parseGrokStream(strings.NewReader(strings.Join(lines, "\n")), "", streamCallbacks{})
	if err != nil {
		return model.ChatMessage{}, err
	}
	response.Content = strings.TrimSpace(response.Content)
	if response.Error != nil {
		errorText := formatGrokUserError(*response.Error)
		if response.Content != "" {
			errorText = "\n\n" + errorText
		}
		pushTextBlock(&response.ContentBlocks, errorText)
		response.Content += errorText
	}
	id := fmt.Sprintf("assistant-%s", run.RunID)
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	usage := response.Usage
	if usage == nil {
		usage = run.Usage
	}
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       response.Content,
		Timestamp:     timestamp,
		ToolCalls:     response.ToolCalls,
		ContentBlocks: response.ContentBlocks,
		Cancelled:     run.Cancelled || response.Cancelled,
		Model:         run.Model,
		ExecutionMode: run.ExecutionMode,
		ThinkingLevel: run.ThinkingLevel,
		EffortLevel:   run.EffortLevel,
		Recovered:     run.Recovered,
		Usage:         usage,
	}, nil
}
