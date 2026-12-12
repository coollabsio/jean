package opencode

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// Re-attaching to a 1.x turn that ran on the server while Jean was closed
// (#1021). 1.x has no prompt id, so the turn is the assistant messages the
// session created after the turn started.

// v1TurnAPI marks a 1.x turn in model.OpenCodeTurnRef.
const v1TurnAPI = "1"

// errV1TurnLost: the server has no reply for the turn, or the turn stopped
// before it finished (its server stopped). Also used for any turn whose
// server version changed.
var errV1TurnLost = errors.New("The OpenCode turn was interrupted before it finished")

// v1RecordTurn stores the turn on its run before the message POST, so a
// restarted Jean can re-attach to it. Only a recorded turn may survive Jean
// quitting.
func v1RecordTurn(rt *core.Runtime, req turnRequest, opencodeSessionID string, startedAt time.Time) {
	writer, err := store.ResumeRunLogWriter(rt, req.SessionID, req.RunID)
	if err == nil {
		err = writer.SetOpencodeTurn(model.OpenCodeTurnRef{
			SessionID: opencodeSessionID, API: v1TurnAPI, StartedAtMs: uint64(startedAt.UnixMilli()),
		})
		_ = writer.Close()
	}
	switch {
	case err != nil:
		log.Printf("OpenCode: could not record the turn for recovery: %v", err)
	case runtime.GOOS != "windows":
		registry.MarkCancelFlagSurvivable(req.SessionID)
	}
}

// resumeTurnV1 shows the reply so far, follows the rest of the turn on SSE
// until the session is idle, then rebuilds the whole reply from the session
// history. It does not emit chat:done or chat:error: the caller does, after
// it saved the reply. With an error it returns the partial reply.
func resumeTurnV1(ctx context.Context, rt *core.Runtime, server opencodeserver.Server, req turnRequest, turn model.OpenCodeTurnRef) (response, error) {
	baseURL, workingDir, opencodeSessionID := server.URL, req.WorkingDir, turn.SessionID
	registry.UpdateCancelFlagContext(req.SessionID, opencodeSessionID, workingDir)
	if runtime.GOOS != "windows" {
		registry.MarkCancelFlagSurvivable(req.SessionID)
	}

	sub := newV1Subscriber(ctx, rt, req.SessionID, req.WorktreeID, req.RunID, req.ExecutionMode)
	unsubscribe := v1Subscribe(opencodeSessionID, workingDir, sub)
	defer unsubscribe()
	v1EnsureListener(baseURL, workingDir)
	v1WaitForSSEConnection(ctx, v1SSEConnectWait, workingDir)

	messages, err := v1TurnMessages(ctx, baseURL, workingDir, turn)
	if err != nil {
		return response{SessionID: opencodeSessionID}, err
	}
	v1ReplayParts(sub, v1MessageParts(messages), workingDir)
	v1ResurfacePermissions(ctx, baseURL, workingDir, opencodeSessionID)

	idle := v1WaitForSessionIdle(sub, baseURL, workingDir, opencodeSessionID)
	messages, err = v1FinalTurnMessages(ctx, baseURL, workingDir, turn)
	if err != nil {
		// The first snapshot is older than what SSE streamed, and it cannot
		// prove the turn finished: keep the SSE reply and report the error.
		blocks, toolCalls := sub.takeAccumulated()
		reply := v1CancelledResponseFromSSE(opencodeSessionID, blocks, toolCalls)
		if ctx.Err() != nil {
			return reply, nil
		}
		reply.Cancelled = false
		if msg, ok := sub.takeUpstreamError(); ok {
			return reply, errors.New(msg)
		}
		log.Printf("OpenCode: 1.x turn of run %s has no final history (idle=%v): %v", req.RunID, idle, err)
		return reply, err
	}
	reply := v1ReplyFromMessages(ctx, req, workingDir, opencodeSessionID, messages)
	if ctx.Err() != nil {
		reply.Cancelled = true
		return reply, nil
	}
	if msg, ok := sub.takeUpstreamError(); ok {
		return reply, errors.New(msg)
	}
	if len(messages) > 0 {
		if msg, ok := v1ExtractErrorMessage(messages[len(messages)-1]); ok {
			return reply, errors.New(msg)
		}
	}
	if !idle || !v1TurnFinished(messages) {
		log.Printf("OpenCode: 1.x turn of run %s was lost (idle=%v, messages=%d)", req.RunID, idle, len(messages))
		return reply, errV1TurnLost
	}
	return reply, nil
}

// v1FinalHistoryAttempts and v1FinalHistoryRetryWait bound the retries of
// the history fetch that builds the final reply. Vars for tests.
var (
	v1FinalHistoryAttempts  = 3
	v1FinalHistoryRetryWait = time.Second
)

// v1FinalTurnMessages loads the turn's messages after it ended, with
// retries: only this fetch has the whole reply and its completion time.
func v1FinalTurnMessages(ctx context.Context, baseURL, workingDir string, turn model.OpenCodeTurnRef) ([]any, error) {
	var err error
	for attempt := 1; attempt <= v1FinalHistoryAttempts; attempt++ {
		var messages []any
		if messages, err = v1TurnMessages(ctx, baseURL, workingDir, turn); err == nil {
			return messages, nil
		}
		log.Printf("OpenCode: final history fetch %d/%d failed: %v", attempt, v1FinalHistoryAttempts, err)
		if attempt < v1FinalHistoryAttempts {
			time.Sleep(v1FinalHistoryRetryWait)
		}
	}
	return nil, err
}

// v1TurnMessages lists the assistant messages of the turn, oldest first.
func v1TurnMessages(ctx context.Context, baseURL, workingDir string, turn model.OpenCodeTurnRef) ([]any, error) {
	resp, err := v1Send(context.WithoutCancel(ctx), v1TurnTimeout, http.MethodGet,
		v1Query(v1URL(baseURL, "session", turn.SessionID, "message"), workingDir, true), nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to load the OpenCode session history: %v", err)
	}
	if !resp.ok() {
		return nil, fmt.Errorf("Failed to load the OpenCode session history: status=%d", resp.status)
	}
	parsed, err := parseJSON(resp.body)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse the OpenCode session history: %v", err)
	}
	all, _ := parsed.([]any)
	var turnMessages []any
	for _, message := range all {
		info, _ := jsonGet(message, "info")
		created, _ := jsonU64(jsonPath(info, "time"), "created")
		if jsonStrOr(info, "role", "") == "assistant" && created >= turn.StartedAtMs {
			turnMessages = append(turnMessages, message)
		}
	}
	return turnMessages, nil
}

func v1MessageParts(messages []any) []any {
	var parts []any
	for _, message := range messages {
		list, _ := jsonGet(message, "parts")
		items, _ := list.([]any)
		parts = append(parts, items...)
	}
	return parts
}

// v1ReplayParts shows the parts that ran while Jean was closed and marks
// them seen, so the SSE events that follow emit only what is new.
func v1ReplayParts(sub *v1Subscriber, parts []any, workingDir string) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	for _, part := range parts {
		// A part SSE already streamed emits only its unseen suffix here. A
		// new part is only tracked (tools are emitted), so emit its text.
		_, seen := sub.tracked[jsonStrOr(part, "id", "")]
		v1ProcessMessagePart(part, sub, workingDir)
		text := jsonStrOr(part, "text", "")
		switch {
		case seen || text == "" || sub.cancelled():
		case jsonStrOr(part, "type", "") == "text":
			sub.emitChunk(text)
		case jsonStrOr(part, "type", "") == "reasoning":
			sub.emitThinking(text)
		}
	}
}

// v1ReplyFromMessages builds the turn's reply from its assistant messages.
func v1ReplyFromMessages(ctx context.Context, req turnRequest, workingDir, opencodeSessionID string, messages []any) response {
	var usage *model.UsageData
	var content string
	var toolCalls []model.ToolCall
	var blocks []model.ContentBlock
	if len(messages) > 0 {
		merged := map[string]any{"parts": v1MessageParts(messages)}
		content, toolCalls, blocks, usage = v1ParseMessageParts(ctx, emitter{}, req, workingDir, merged, true)
	}
	blocks = mergeConsecutiveThinking(blocks)
	return response{Content: content, SessionID: opencodeSessionID, ToolCalls: toolCalls, ContentBlocks: blocks, Usage: usage}
}

// v1TurnFinished: the last assistant message of the turn completed.
func v1TurnFinished(messages []any) bool {
	if len(messages) == 0 {
		return false
	}
	_, completed := jsonU64(jsonPath(messages[len(messages)-1], "info", "time"), "completed")
	return completed
}

// v1ResurfacePermissions shows again the permission requests of the turn
// (its session or a child) asked while Jean was closed: their events are
// gone, and the turn waits for an answer.
func v1ResurfacePermissions(ctx context.Context, baseURL, workingDir, opencodeSessionID string) {
	resp, err := v1Send(ctx, v1TurnTimeout, http.MethodGet, v1Query(baseURL+"/permission", workingDir, true), nil)
	if err != nil || !resp.ok() {
		log.Printf("OpenCode: could not list pending permissions: %v", err)
		return
	}
	parsed, err := parseJSON(resp.body)
	if err != nil {
		return
	}
	requests, _ := parsed.([]any)
	for _, request := range requests {
		sessionID := jsonStrOr(request, "sessionID", "")
		v1RestoreLineage(ctx, baseURL, workingDir, sessionID)
		if root, _, ok := v1Resolve(sessionID); ok && root == opencodeSessionID {
			v1HandlePermissionAsked("permission.asked", request, "", false)
		}
	}
}

// v1RestoreLineageDepth bounds the walk up a session's parents.
const v1RestoreLineageDepth = 16

// v1RestoreLineage loads the parents of a session from the server until it
// reaches a session Jean follows. After a restart the child→parent links of
// a running turn are gone (SSE does not send old sessions again), so without
// them a subagent's pending permission would not reach its turn.
func v1RestoreLineage(ctx context.Context, baseURL, workingDir, sessionID string) {
	for range v1RestoreLineageDepth {
		if _, _, ok := v1Resolve(sessionID); ok || sessionID == "" {
			return
		}
		resp, err := v1Send(ctx, v1TurnTimeout, http.MethodGet,
			v1Query(v1URL(baseURL, "session", sessionID), workingDir, true), nil)
		if err != nil || !resp.ok() {
			return
		}
		parsed, err := parseJSON(resp.body)
		if err != nil {
			return
		}
		parentID := jsonStrOr(parsed, "parentID", "")
		if parentID == "" {
			return
		}
		v1RememberParent(sessionID, parentID)
		sessionID = parentID
	}
}
