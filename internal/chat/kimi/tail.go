package kimi

import (
	"fmt"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Tail timeouts (Rust: 120 s before any output, 2 s after the host died).
var (
	startupTimeout     = 120 * time.Second
	deadProcessTimeout = 2 * time.Second
)

// kimiEvents emits one session's Kimi events with a chunk coalescer.
type kimiEvents struct {
	events    backend.Events
	coalescer *proc.ChunkCoalescer
}

func newKimiEvents(rt *core.Runtime, sessionID, worktreeID string) *kimiEvents {
	return &kimiEvents{events: backend.NewEvents(rt, sessionID, worktreeID), coalescer: proc.NewChunkCoalescer()}
}

// pushChunk buffers a text delta (push_kimi_chunk).
func (e *kimiEvents) pushChunk(text string) {
	if batch := e.coalescer.Push(text); batch != "" {
		e.events.Chunk(batch, "")
	}
}

// flush emits buffered text; it runs before any other event so order holds
// (flush_kimi_chunks).
func (e *kimiEvents) flush() {
	if batch := e.coalescer.Flush(); batch != "" {
		e.events.Chunk(batch, "")
	}
}

// item emits the events of one non-text stream item.
func (e *kimiEvents) item(item streamItem) {
	switch item.kind {
	case itemThinking:
		e.events.Thinking(item.text)
	case itemToolStart:
		e.events.ToolUse(item.id, item.name, item.input, "")
		e.events.ToolBlock(item.id)
	case itemToolResult:
		e.events.ToolResult(item.id, item.output, nil)
	}
}

// tailOutput follows the host's run log until the result marker, an error
// marker, or the host's death. Rust: tail_kimi_output.
func tailOutput(rt *core.Runtime, sessionID, worktreeID, outputFile string, pid int) (*kimiResponse, error) {
	tailer, err := proc.NewTailerFromStart(outputFile)
	if err != nil {
		return nil, err
	}
	defer tailer.Close()
	runID := backend.RunIDFromOutputFile(outputFile)
	response := &kimiResponse{}
	events := newKimiEvents(rt, sessionID, worktreeID)
	startedAt := time.Now()
	lastOutputAt := time.Now()
	receivedOutput, completed := false, false

	for {
		lines, err := tailer.Poll()
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			value, ok := decodeLine(strings.TrimSpace(line))
			if !ok {
				continue
			}
			if object, isObject := value.(map[string]any); isObject {
				handled, err := acp.HandleLogEvent(rt, sessionID, worktreeID, runID, object)
				if err != nil {
					return nil, err
				}
				if handled {
					continue
				}
			}
			ended, err := mergeHostLine(response, value)
			if err != nil {
				events.flush()
				return nil, err
			}
			completed = completed || ended
			if item, ok := parseStreamItem(value); ok {
				applyStreamItem(response, item)
				if item.kind == itemText {
					events.pushChunk(item.text)
				} else {
					events.flush()
					events.item(item)
				}
			}
			receivedOutput = true
			lastOutputAt = time.Now()
		}

		if deadline, ok := events.coalescer.Deadline(); ok && !time.Now().Before(deadline) {
			events.flush()
		}
		if completed {
			break
		}
		if !platform.IsProcessAlive(pid) {
			if !receivedOutput && time.Since(startedAt) > startupTimeout ||
				receivedOutput && time.Since(lastOutputAt) > deadProcessTimeout {
				response.Cancelled = true
				break
			}
		}
		sleepFor := proc.NextPollInterval(len(lines) > 0, time.Since(lastOutputAt))
		if deadline, ok := events.coalescer.Deadline(); ok {
			sleepFor = min(sleepFor, max(time.Until(deadline), 0))
		}
		time.Sleep(sleepFor)
	}
	events.flush()
	response.Content = strings.TrimSpace(response.Content)
	return response, nil
}

// parseRunToMessage rebuilds a Kimi run's assistant message from its run
// log. Rust: parse_kimi_run_to_message.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	response := &kimiResponse{}
	for _, line := range lines {
		value, ok := decodeLine(strings.TrimSpace(line))
		if !ok {
			continue
		}
		if _, err := mergeHostLine(response, value); err != nil {
			return model.ChatMessage{}, err
		}
		if item, ok := parseStreamItem(value); ok {
			applyStreamItem(response, item)
		}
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
		Content:       strings.TrimSpace(response.Content),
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

// finishResponse adds the plan tool in plan mode and emits chat:done unless
// the turn was cancelled. Rust: finish_kimi_response.
func finishResponse(rt *core.Runtime, sessionID, worktreeID, executionMode string, response *kimiResponse) *kimiResponse {
	if response.Cancelled {
		return response
	}
	events := backend.NewEvents(rt, sessionID, worktreeID)
	waitingForPlan := executionMode == "plan"
	if waitingForPlan {
		if tool, ok := injectSyntheticPlan(response); ok {
			events.ToolUse(tool.ID, tool.Name, tool.Input, "")
			events.ToolBlock(tool.ID)
		}
	}
	events.Done(waitingForPlan)
	return response
}
