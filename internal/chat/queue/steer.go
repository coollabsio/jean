package queue

import (
	"context"
	"encoding/json"
	"log"
	"runtime"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// Queue steering: while a turn runs, queued prompts that were queued for the
// running backend go into the live turn instead of waiting for it to end.
// Each backend's Steerer sends the text, writes steered_user_message to the
// run log, and emits chat:steered. Rust: drain_queue_into_{codex,opencode,
// pi,claude,grok}_turn and the steer_* commands.

// steer sends text into the live turn of b.
func steer(ctx context.Context, rt *core.Runtime, b model.Backend, req backend.SteerRequest) error {
	steerer, err := backend.Capability[backend.Steerer](b)
	if err != nil {
		return err
	}
	return steerer.Steer(ctx, rt, req)
}

// autoSteerEnabled is the user's preference for steering queued prompts into
// b's live turn (all default off).
func autoSteerEnabled(rt *core.Runtime, b model.Backend) bool {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return false
	}
	switch b {
	case model.BackendCodex:
		return prefs.CodexAutoSteerEnabled
	case model.BackendOpencode:
		return prefs.OpencodeAutoSteerEnabled
	case model.BackendPi:
		return prefs.PiAutoSteerEnabled
	case model.BackendClaude:
		return prefs.ClaudeAutoSteerEnabled
	case model.BackendGrok:
		return prefs.GrokAutoSteerEnabled
	}
	return false
}

// turnIsLive reports whether b has a turn that can take steering now: a
// started Codex turn in the registry, else a Running run of b in metadata.
func turnIsLive(rt *core.Runtime, b model.Backend, sessionID string) bool {
	if b == model.BackendCodex {
		// Registered with an empty turn id before turn/started: too early.
		_, turnID, ok := registry.CodexTurn(sessionID)
		return ok && turnID != ""
	}
	m, err := store.LoadMetadata(rt, sessionID)
	if err != nil || m == nil {
		return false
	}
	for i := len(m.Runs) - 1; i >= 0; i-- {
		if run := m.Runs[i]; run.Status == model.RunRunning && run.Backend != nil && *run.Backend == b {
			return true
		}
	}
	return false
}

// steerDrain pops steerable prompts from the queue front, in order, into the
// live turn of b. It stops at the first prompt that is not for b, so queue
// order holds. A failed steer puts the prompt back at the front; the normal
// drain sends it when the run ends.
func steerDrain(rt *core.Runtime, b model.Backend, worktreeID, worktreePath, sessionID string) {
	if !autoSteerEnabled(rt, b) {
		return
	}
	// The Pi and Claude hosts take steers over Unix sockets only.
	if (b == model.BackendPi || b == model.BackendClaude) && runtime.GOOS == "windows" {
		return
	}
	label := steerLabels[b]
	for turnIsLive(rt, b, sessionID) {
		var popped model.Value
		queue, err := mutateQueue(rt, sessionID, func(m *model.SessionMetadata) {
			if len(m.QueuedMessages) > 0 && isSteerableFor(object(m.QueuedMessages[0]), b) {
				popped = m.QueuedMessages[0]
				m.QueuedMessages = slices.Delete(m.QueuedMessages, 0, 1)
			}
		})
		if err != nil {
			log.Printf("[%s] failed to read queue session=%s: %v", label, sessionID, err)
			return
		}
		if popped == nil {
			return
		}
		emitQueue(rt, sessionID, queue)

		text, err := buildWithRefs(object(popped))
		if err != nil {
			log.Printf("[%s] invalid queued message, skipping session=%s: %v", label, sessionID, err)
			continue
		}
		req := backend.SteerRequest{WorktreeID: worktreeID, WorktreePath: worktreePath, SessionID: sessionID}
		if b == model.BackendCodex {
			// Codex sends the attachments as turn input; the text is what
			// chat:steered shows.
			req.Text, req.Queued = text, json.RawMessage(popped)
		} else {
			req.Text = strings.TrimSpace(text)
		}
		if strings.TrimSpace(text) == "" {
			continue
		}

		log.Printf("[%s] steering queued message into running turn session=%s", label, sessionID)
		if err := steer(context.Background(), rt, b, req); err != nil {
			log.Printf("[%s] steer failed, requeueing at front session=%s: %v", label, sessionID, err)
			requeueFront(rt, sessionID, popped)
			return
		}
	}
}

var steerLabels = map[model.Backend]string{
	model.BackendCodex:    "CodexSteer",
	model.BackendOpencode: "OpenCodeSteer",
	model.BackendPi:       "PiSteer",
	model.BackendClaude:   "ClaudeSteer",
	model.BackendGrok:     "GrokSteer",
}

// --- Steer commands ------------------------------------------------------

type steerArgs struct {
	WorktreeID   string          `json:"worktreeId"`
	WorktreePath string          `json:"worktreePath"`
	SessionID    string          `json:"sessionId"`
	Message      string          `json:"message"`
	Queued       json.RawMessage `json:"queuedMessage"`
}

// steerCommand registers steer_<backend>_turn: inject text into the running
// turn, or fail so the frontend falls back to the queue or cancel+send.
func steerCommand(name string, b model.Backend, required []string) {
	core.CommandRequired(name, required, func(ctx context.Context, rt *core.Runtime, a steerArgs) (any, error) {
		if err := validateSessionID(a.SessionID); err != nil {
			return nil, err
		}
		req := backend.SteerRequest{WorktreeID: a.WorktreeID, WorktreePath: a.WorktreePath, SessionID: a.SessionID, Text: a.Message}
		if b == model.BackendCodex && len(a.Queued) > 0 && string(a.Queued) != "null" {
			queued, err := model.RawValue(a.Queued)
			if err != nil {
				return nil, err
			}
			text, err := buildWithRefs(object(queued))
			if err != nil {
				return nil, err
			}
			req.Text, req.Queued = text, json.RawMessage(queued)
		}
		return nil, steer(ctx, rt, b, req)
	})
}

// TriggerQueueSteer implements backend.Queue: a backend whose turn just
// became steerable drains the prompts queued before that.
func (service) TriggerQueueSteer(rt *core.Runtime, b model.Backend, worktreeID, worktreePath, sessionID string) {
	if _, ok := steerLabels[b]; !ok {
		log.Printf("[QueueSteer] %s turns do not take queued prompts, session=%s", b, sessionID)
		return
	}
	go steerDrain(rt, b, worktreeID, worktreePath, sessionID)
}
