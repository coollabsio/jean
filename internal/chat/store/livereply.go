package store

import (
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Live replies of running turns whose backend writes the reply to the run
// log only when the turn ends (synthetic replies: OpenCode, Cursor, ...).
// Without it, a client that reconnects mid-turn loads an empty running
// message and never sees the text streamed before it reconnected (#1021).
// The shared chat events (backend.Events) feed it.

type liveReply struct {
	runID     string
	blocks    []model.ContentBlock
	toolCalls []model.ToolCall
}

var (
	liveMu      sync.Mutex
	liveReplies = map[string]*liveReply{}
)

// BeginLiveReply starts recording the streamed reply of a session's run.
// It replaces the record of an earlier run of the session.
func BeginLiveReply(sessionID, runID string) {
	liveMu.Lock()
	liveReplies[sessionID] = &liveReply{runID: runID}
	liveMu.Unlock()
}

// EndLiveReply drops the record of the run. A newer run's record is kept.
func EndLiveReply(sessionID, runID string) {
	liveMu.Lock()
	if r := liveReplies[sessionID]; r != nil && r.runID == runID {
		delete(liveReplies, sessionID)
	}
	liveMu.Unlock()
}

func updateLiveReply(sessionID string, update func(*liveReply)) {
	liveMu.Lock()
	if r := liveReplies[sessionID]; r != nil {
		update(r)
	}
	liveMu.Unlock()
}

// RecordLiveText appends streamed reply text. A runID that is not the
// recorded run's (a late chunk of a cancelled run) is dropped; "" is not
// checked.
func RecordLiveText(sessionID, runID, text string) {
	updateLiveReply(sessionID, func(r *liveReply) {
		if runID != "" && r.runID != runID {
			return
		}
		if n := len(r.blocks); n > 0 && r.blocks[n-1].Type == model.BlockText {
			r.blocks[n-1].Text += text
			return
		}
		r.blocks = append(r.blocks, model.ContentBlock{Type: model.BlockText, Text: text})
	})
}

// RecordLiveThinking appends streamed thinking text.
func RecordLiveThinking(sessionID, text string) {
	updateLiveReply(sessionID, func(r *liveReply) {
		if n := len(r.blocks); n > 0 && r.blocks[n-1].Type == model.BlockThinking {
			r.blocks[n-1].Thinking += text
			return
		}
		r.blocks = append(r.blocks, model.ContentBlock{Type: model.BlockThinking, Thinking: text})
	})
}

// RecordLiveToolUse records a tool call; a repeated id updates its input.
func RecordLiveToolUse(sessionID string, call model.ToolCall) {
	updateLiveReply(sessionID, func(r *liveReply) {
		for i := range r.toolCalls {
			if r.toolCalls[i].ID == call.ID {
				r.toolCalls[i].Name, r.toolCalls[i].Input = call.Name, call.Input
				return
			}
		}
		r.toolCalls = append(r.toolCalls, call)
	})
}

// RecordLiveToolBlock places a recorded tool call in the reply, once.
func RecordLiveToolBlock(sessionID, toolCallID string) {
	updateLiveReply(sessionID, func(r *liveReply) {
		for _, b := range r.blocks {
			if b.Type == model.BlockToolUse && b.ToolCallID == toolCallID {
				return
			}
		}
		r.blocks = append(r.blocks, model.ContentBlock{Type: model.BlockToolUse, ToolCallID: toolCallID})
	})
}

// RecordLiveToolResult sets a recorded tool call's output.
func RecordLiveToolResult(sessionID, toolUseID, output string, isError *bool) {
	updateLiveReply(sessionID, func(r *liveReply) {
		for i := range r.toolCalls {
			if r.toolCalls[i].ID == toolUseID {
				r.toolCalls[i].Output, r.toolCalls[i].IsError = &output, isError
				return
			}
		}
	})
}

// LiveToolCall returns a tool call of the reply that a session streams now.
func LiveToolCall(sessionID, toolUseID string) (model.ToolCall, bool) {
	liveMu.Lock()
	defer liveMu.Unlock()
	if r := liveReplies[sessionID]; r != nil {
		for _, call := range r.toolCalls {
			if call.ID == toolUseID {
				return call, true
			}
		}
	}
	return model.ToolCall{}, false
}

// HasOpenLiveTool reports whether any call of the named tool still lacks
// a result. Parallel calls can finish in any order.
func HasOpenLiveTool(sessionID, name string) bool {
	liveMu.Lock()
	defer liveMu.Unlock()
	if r := liveReplies[sessionID]; r != nil {
		for _, call := range r.toolCalls {
			if call.Name == name && call.Output == nil {
				return true
			}
		}
	}
	return false
}

// fillFromLiveReply gives the running message of runID the reply streamed so
// far, when its run log has none yet.
func fillFromLiveReply(sessionID, runID string, msg *model.ChatMessage) {
	if msg.Content != "" || len(msg.ToolCalls) > 0 {
		return
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	r := liveReplies[sessionID]
	if r == nil || r.runID != runID {
		return
	}
	msg.ContentBlocks = append([]model.ContentBlock(nil), r.blocks...)
	msg.ToolCalls = append([]model.ToolCall(nil), r.toolCalls...)
	msg.Content = ""
	for _, b := range r.blocks {
		if b.Type == model.BlockText {
			msg.Content += b.Text
		}
	}
}
