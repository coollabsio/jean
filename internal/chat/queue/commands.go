package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/background"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// service implements backend.Queue.
type service struct{}

var _ backend.Queue = service{}

// DrainQueue implements backend.Queue.
func (service) DrainQueue(rt *core.Runtime, worktreeID, worktreePath, sessionID string) {
	startDrain(rt, worktreeID, worktreePath, sessionID, false)
}

func init() {
	backend.SetQueue(service{})
	background.SetWakeupFirer(fireDue)
	projects.SendPromptToNewWorktree = sendPromptToNewWorktree

	session := []string{"worktree_id", "worktree_path", "session_id"}
	withField := func(fields ...string) []string { return append(slices.Clone(session), fields...) }

	core.CommandRequired("enqueue_message", withField("message"), enqueueMessage)
	core.CommandRequired("dequeue_message", session, dequeueMessage)
	core.CommandRequired("remove_queued_message", withField("message_id"), removeQueuedMessage)
	core.CommandRequired("update_queued_message", withField("message_id", "edit"), updateQueuedMessage)
	core.CommandRequired("clear_message_queue", session, clearMessageQueue)
	core.CommandRequired("move_queued_message_front", withField("message_id"), moveQueuedMessageFront)

	steerCommand("steer_codex_turn", model.BackendCodex, []string{"worktree_id", "session_id", "message"})
	steerCommand("steer_opencode_turn", model.BackendOpencode, []string{"worktree_id", "worktree_path", "session_id", "message"})
	steerCommand("steer_pi_turn", model.BackendPi, []string{"worktree_id", "session_id", "message"})
	steerCommand("steer_claude_turn", model.BackendClaude, []string{"worktree_id", "session_id", "message"})
	steerCommand("steer_grok_turn", model.BackendGrok, []string{"worktree_id", "session_id", "message"})

	core.CommandRequired("cancel_session_wakeup", []string{"session_id"}, func(_ context.Context, rt *core.Runtime, a queueArgs) (bool, error) {
		if err := validateSessionID(a.SessionID); err != nil {
			return false, err
		}
		cleared, err := cancelWakeup(rt, a.SessionID)
		return cleared != nil, err
	})
	core.CommandRequired("get_scheduled_wakeup", []string{"session_id"}, func(_ context.Context, rt *core.Runtime, a queueArgs) (*model.ScheduledWakeup, error) {
		if err := validateSessionID(a.SessionID); err != nil {
			return nil, err
		}
		return scheduledWakeup(rt, a.SessionID)
	})
	core.CommandRequired("list_sub_session_worktrees", []string{"session_id"}, func(_ context.Context, rt *core.Runtime, a queueArgs) ([]projects.Worktree, error) {
		return subSessionWorktrees(rt, a.SessionID)
	})
	core.CommandRequired("list_pending_wakeups", nil, func(context.Context, *core.Runtime, struct{}) ([]PendingWakeupEntry, error) {
		return listPendingWakeups(), nil
	})
}

// validateSessionID rejects ids that are not one path component. The store
// joins the id into sessions/data/<id> and creates that directory, so
// "../x" from a WebSocket client would reach outside the data dir.
func validateSessionID(id string) error {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) || strings.ContainsRune(id, 0) {
		return fmt.Errorf("Invalid session id: %s", id)
	}
	return nil
}

type queueArgs struct {
	WorktreeID   string          `json:"worktreeId"`
	WorktreePath string          `json:"worktreePath"`
	SessionID    string          `json:"sessionId"`
	MessageID    string          `json:"messageId"`
	Message      json.RawMessage `json:"message"`
	Edit         json.RawMessage `json:"edit"`
}

// enqueueMessage pushes a message onto the queue, returns the queue, and
// starts the drain.
func enqueueMessage(_ context.Context, rt *core.Runtime, a queueArgs) ([]model.Value, error) {
	if err := validateSessionID(a.SessionID); err != nil {
		return nil, err
	}
	message, err := model.RawValue(a.Message)
	if err != nil {
		return nil, fmt.Errorf("Invalid field 'message': %v", err)
	}
	return push(rt, a.WorktreeID, a.WorktreePath, a.SessionID, message)
}

// dequeueMessage removes and returns the queue head, null when the queue is
// empty, so two racing clients never both take one message.
func dequeueMessage(_ context.Context, rt *core.Runtime, a queueArgs) (any, error) {
	if err := validateSessionID(a.SessionID); err != nil {
		return nil, err
	}
	var head model.Value
	queue, err := mutateQueue(rt, a.SessionID, func(m *model.SessionMetadata) {
		if len(m.QueuedMessages) > 0 {
			head = m.QueuedMessages[0]
			m.QueuedMessages = slices.Delete(m.QueuedMessages, 0, 1)
		}
	})
	if err != nil {
		return nil, err
	}
	emitQueue(rt, a.SessionID, queue)
	if head == nil {
		return nil, nil
	}
	return head, nil
}

func removeQueuedMessage(_ context.Context, rt *core.Runtime, a queueArgs) (any, error) {
	if err := validateSessionID(a.SessionID); err != nil {
		return nil, err
	}
	queue, err := mutateQueue(rt, a.SessionID, func(m *model.SessionMetadata) {
		m.QueuedMessages = slices.DeleteFunc(m.QueuedMessages, func(v model.Value) bool {
			id, ok := queuedID(v)
			return ok && id == a.MessageID
		})
	})
	if err != nil {
		return nil, err
	}
	emitQueue(rt, a.SessionID, queue)
	return nil, nil
}

// updateQueuedMessage replaces a queued message's text and attachments;
// false when it is no longer queued.
func updateQueuedMessage(_ context.Context, rt *core.Runtime, a queueArgs) (bool, error) {
	if err := validateSessionID(a.SessionID); err != nil {
		return false, err
	}
	edit, err := parseEdit(a.Edit)
	if err != nil {
		return false, err
	}
	var updated bool
	queue, err := mutateQueue(rt, a.SessionID, func(m *model.SessionMetadata) {
		updated = applyEdit(m.QueuedMessages, a.MessageID, edit)
	})
	if err != nil {
		return false, err
	}
	if updated {
		emitQueue(rt, a.SessionID, queue)
	}
	return updated, nil
}

// parseEdit decodes QueuedMessageEdit, whose fields are all required.
func parseEdit(raw json.RawMessage) (queuedMessageEdit, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return queuedMessageEdit{}, fmt.Errorf("Invalid field 'edit': %v", err)
	}
	var edit queuedMessageEdit
	for _, f := range []struct {
		key string
		dst any
	}{
		{"message", &edit.Message},
		{"pendingImages", &edit.PendingImages},
		{"pendingFiles", &edit.PendingFiles},
		{"pendingSkills", &edit.PendingSkills},
		{"pendingTextFiles", &edit.PendingTextFiles},
	} {
		v, ok := fields[f.key]
		if !ok {
			return queuedMessageEdit{}, fmt.Errorf("Invalid field 'edit': missing field `%s`", f.key)
		}
		if string(v) == "null" {
			return queuedMessageEdit{}, fmt.Errorf("Invalid field 'edit': invalid type: null for `%s`", f.key)
		}
		if err := json.Unmarshal(v, f.dst); err != nil {
			return queuedMessageEdit{}, fmt.Errorf("Invalid field 'edit': %v", err)
		}
	}
	return edit, nil
}

func clearMessageQueue(_ context.Context, rt *core.Runtime, a queueArgs) (any, error) {
	if err := validateSessionID(a.SessionID); err != nil {
		return nil, err
	}
	if _, err := mutateQueue(rt, a.SessionID, func(m *model.SessionMetadata) { m.QueuedMessages = nil }); err != nil {
		return nil, err
	}
	emitQueue(rt, a.SessionID, nil)
	return nil, nil
}

// moveQueuedMessageFront promotes a queued message ("Send now"). false when
// it is no longer queued (another client took or removed it): the caller
// aborts its send. A session that went idle mid-click still picks the
// message up, and the explicit retry releases a held queue.
func moveQueuedMessageFront(_ context.Context, rt *core.Runtime, a queueArgs) (bool, error) {
	if err := validateSessionID(a.SessionID); err != nil {
		return false, err
	}
	var moved bool
	queue, err := mutateQueue(rt, a.SessionID, func(m *model.SessionMetadata) {
		if i := indexOfID(m.QueuedMessages, a.MessageID); i >= 0 {
			msg := m.QueuedMessages[i]
			m.QueuedMessages = slices.Insert(slices.Delete(m.QueuedMessages, i, i+1), 0, msg)
			moved = true
		}
	})
	if err != nil {
		return false, err
	}
	if moved {
		emitQueue(rt, a.SessionID, queue)
		startDrain(rt, a.WorktreeID, a.WorktreePath, a.SessionID, true)
	}
	return moved, nil
}
