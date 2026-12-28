package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"sync"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// The session queue. The persisted SessionMetadata.queued_messages is the
// source of truth, shared by every client: each change is one
// read-modify-write under the session's metadata lock
// (store.WithExistingMetadataMut), followed by a queue:updated event with
// the whole queue.

const (
	eventQueueUpdated  = "queue:updated"
	eventQueueHeld     = "queue:held"
	eventQueueReleased = "queue:released"
	eventQueueReturned = "queue:returned"
)

// The payload keys are in sorted order.
type queueUpdatedEvent struct {
	Queue     []model.Value `json:"queue"`
	SessionID string        `json:"sessionId"`
}

type queueHeldEvent struct {
	Reason     string `json:"reason"`
	SessionID  string `json:"sessionId"`
	WorktreeID string `json:"worktreeId"`
}

type queueReleasedEvent struct {
	SessionID string `json:"sessionId"`
}

type queueReturnedEvent struct {
	Message    model.Value `json:"message"`
	SessionID  string      `json:"sessionId"`
	WorktreeID string      `json:"worktreeId"`
}

func emit(rt *core.Runtime, event string, payload any) {
	if err := rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s event: %v", event, err)
	}
}

func emitQueue(rt *core.Runtime, sessionID string, queue []model.Value) {
	if queue == nil {
		queue = []model.Value{}
	}
	emit(rt, eventQueueUpdated, queueUpdatedEvent{Queue: queue, SessionID: sessionID})
}

// mutateQueue runs f on the session's queue under its metadata lock and
// returns a copy of the queue after f.
func mutateQueue(rt *core.Runtime, sessionID string, f func(m *model.SessionMetadata)) ([]model.Value, error) {
	var queue []model.Value
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		f(m)
		queue = slices.Clone(m.QueuedMessages)
	})
	return queue, err
}

// push appends to the session's queue and starts its drain.
func push(rt *core.Runtime, worktreeID, worktreePath, sessionID string, message model.Value) ([]model.Value, error) {
	queue, err := mutateQueue(rt, sessionID, func(m *model.SessionMetadata) {
		m.QueuedMessages = append(m.QueuedMessages, message)
	})
	if err != nil {
		return nil, err
	}
	emitQueue(rt, sessionID, queue)
	startDrain(rt, worktreeID, worktreePath, sessionID, false)
	return queue, nil
}

// requeueFront puts a taken message back at the head after a lost race.
func requeueFront(rt *core.Runtime, sessionID string, message model.Value) {
	queue, err := mutateQueue(rt, sessionID, func(m *model.SessionMetadata) {
		m.QueuedMessages = slices.Insert(m.QueuedMessages, 0, message)
	})
	if err == nil {
		emitQueue(rt, sessionID, queue)
	}
}

func indexOfID(queue []model.Value, id string) int {
	return slices.IndexFunc(queue, func(v model.Value) bool {
		got, ok := queuedID(v)
		return ok && got == id
	})
}

// queuedMessageEdit is the composer content that replaces a queued
// message's text and attachments. Every field is required.
type queuedMessageEdit struct {
	Message          string
	PendingImages    []json.RawMessage
	PendingFiles     []json.RawMessage
	PendingSkills    []json.RawMessage
	PendingTextFiles []json.RawMessage
}

// applyEdit replaces the message's fields; false when no queued message has
// that id.
func applyEdit(queue []model.Value, id string, edit queuedMessageEdit) bool {
	i := indexOfID(queue, id)
	if i < 0 {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(queue[i], &obj); err != nil {
		return false
	}
	set := func(key string, v any) {
		data, _ := json.Marshal(v)
		obj[key] = data
	}
	set("message", edit.Message)
	set("pendingImages", nonNil(edit.PendingImages))
	set("pendingFiles", nonNil(edit.PendingFiles))
	set("pendingSkills", nonNil(edit.PendingSkills))
	set("pendingTextFiles", nonNil(edit.PendingTextFiles))
	updated, err := model.NewValue(obj)
	if err != nil {
		return false
	}
	queue[i] = updated
	return true
}

func nonNil(items []json.RawMessage) []json.RawMessage {
	if items == nil {
		return []json.RawMessage{}
	}
	return items
}

// --- Drain ---------------------------------------------------------------

// drains guards against two drain loops for one session in this process.
// A trigger that finds a loop running sets again, and the loop runs once
// more before it exits, so a push that lands while the loop is finishing is
// not stranded.
var drains = struct {
	sync.Mutex
	running map[string]bool
	// again holds the release-hold flag of the triggers that came while the
	// loop ran (true wins).
	again map[string]bool
}{running: map[string]bool{}, again: map[string]bool{}}

// drainReturned, when set by a test, runs between a drain loop's return and
// its exit, the window in which a new push must not be stranded.
var drainReturned func(sessionID string)

// runHoldsQueue: a provider rejection (usage limit, auth, API error) means
// the next queued prompt would hit the same wall, so the queue waits for an
// explicit retry.
func runHoldsQueue(run *model.RunEntry) bool {
	return run != nil && run.ProviderRejected
}

func lastRun(m *model.SessionMetadata) *model.RunEntry {
	if len(m.Runs) == 0 {
		return nil
	}
	return &m.Runs[len(m.Runs)-1]
}

// holdQueue reports whether the session's queued prompts wait for an explicit
// user action, and tells the clients why.
func holdQueue(rt *core.Runtime, sessionID, worktreeID string) bool {
	m, err := store.LoadMetadata(rt, sessionID)
	if err != nil || m == nil || len(m.QueuedMessages) == 0 {
		return false
	}
	reason := ""
	switch {
	case runHoldsQueue(lastRun(m)):
		reason = "provider_rejected"
	case m.DelegatedBy != nil && m.DelegatedBy.Stopped:
		reason = "stopped_with_lead"
	default:
		return false
	}
	log.Printf("[QueueDrain] holding queue session=%s reason=%s", sessionID, reason)
	emit(rt, eventQueueHeld, queueHeldEvent{Reason: reason, SessionID: sessionID, WorktreeID: worktreeID})
	return true
}

// startDrain sends the session's queued prompts one by one in the
// background. releaseHold: an explicit user action ("Send now") retries the
// queue head even after a provider rejection; a second rejection holds the
// queue again.
func startDrain(rt *core.Runtime, worktreeID, worktreePath, sessionID string, releaseHold bool) {
	if !releaseHold && holdQueue(rt, sessionID, worktreeID) {
		return
	}
	drains.Lock()
	if drains.running[sessionID] {
		drains.again[sessionID] = drains.again[sessionID] || releaseHold
		drains.Unlock()
		return
	}
	drains.running[sessionID] = true
	drains.Unlock()
	// A successful turn cleared the provider rejection: the queue is running.
	emit(rt, eventQueueReleased, queueReleasedEvent{SessionID: sessionID})

	go func() {
		for {
			drain(rt, worktreeID, worktreePath, sessionID, releaseHold)
			if drainReturned != nil {
				drainReturned(sessionID)
			}
			drains.Lock()
			again, ok := drains.again[sessionID]
			delete(drains.again, sessionID)
			if !ok {
				delete(drains.running, sessionID)
			}
			drains.Unlock()
			if !ok {
				return
			}
			releaseHold = again
		}
	}()
}

// drain is the drain loop.
func drain(rt *core.Runtime, worktreeID, worktreePath, sessionID string, releaseHold bool) {
	for {
		if releaseHold {
			if err := store.ReleaseStoppedChild(rt, sessionID); err != nil {
				log.Printf("[QueueDrain] releasing session=%s failed: %v", sessionID, err)
			}
		} else if holdQueue(rt, sessionID, worktreeID) {
			return
		}
		releaseHold = false
		if registry.IsSessionActivelyManaged(sessionID) {
			// A turn is running: steer the queued prompts into it where the
			// backend and the user's preference allow.
			for _, b := range steerableBackends {
				steerDrain(rt, b, worktreeID, worktreePath, sessionID)
			}
			return
		}

		var queued model.Value
		waiting := false
		remaining, err := mutateQueue(rt, sessionID, func(m *model.SessionMetadata) {
			if m.WaitingForInput {
				waiting = true
				return
			}
			if len(m.QueuedMessages) > 0 {
				queued = m.QueuedMessages[0]
				m.QueuedMessages = slices.Delete(m.QueuedMessages, 0, 1)
			}
		})
		if err != nil {
			log.Printf("[QueueDrain] failed to read queue session=%s: %v", sessionID, err)
			return
		}
		if waiting || queued == nil {
			return
		}
		emitQueue(rt, sessionID, remaining)

		queuedLabel, ok := queuedID(queued)
		if !ok {
			queuedLabel = "<unknown>"
		}
		req, err := sendRequest(rt, queued, worktreeID)
		if err != nil {
			log.Printf("[QueueDrain] dropping malformed queued message session=%s message_id=%s: %v", sessionID, queuedLabel, err)
			continue
		}
		req.SessionID, req.WorktreeID, req.WorktreePath = sessionID, worktreeID, worktreePath
		req.FromQueueDrain = true
		log.Printf("[QueueDrain] processing queued message session=%s message_id=%s", sessionID, queuedLabel)

		_, sendErr := backend.Send(context.Background(), rt, req)
		// Report before taking the next prompt, which would make the session
		// live again before the report looks at it.
		var errMsg *string
		if sendErr != nil {
			msg := sendErr.Error()
			errMsg = &msg
		}
		reportRunEnd(rt, sessionID, errMsg)

		var outcome model.UserTurnOutcome
		var failed *backend.SendError
		switch {
		case errors.As(sendErr, &failed) && failed.Busy:
			// Lost the send race. The next run's end drains again.
			log.Printf("[QueueDrain] session busy, requeueing at front session=%s message_id=%s", sessionID, queuedLabel)
			requeueFront(rt, sessionID, queued)
			return
		case failed != nil:
			log.Printf("[QueueDrain] queued message failed session=%s message_id=%s outcome=%s: %s", sessionID, queuedLabel, failed.UserTurn, failed.Message)
			outcome = failed.UserTurn
		case sendErr != nil:
			// Not a send_chat_message failure (no sender installed): the
			// prompt never ran.
			log.Printf("[QueueDrain] queued message failed session=%s message_id=%s: %v", sessionID, queuedLabel, sendErr)
			outcome = model.TurnNotAccepted
		default:
			outcome = latestRunUserTurn(rt, sessionID)
		}

		// The prompt is not in history: hand it back to the composer.
		if outcome.RestoreDraft() {
			emit(rt, eventQueueReturned, queueReturnedEvent{Message: queued, SessionID: sessionID, WorktreeID: worktreeID})
		}
	}
}

// latestRunUserTurn is the outcome of the session's newest run, the one the
// drain just sent.
func latestRunUserTurn(rt *core.Runtime, sessionID string) model.UserTurnOutcome {
	m, err := store.LoadMetadata(rt, sessionID)
	if err != nil || m == nil || len(m.Runs) == 0 {
		return model.TurnPersisted
	}
	return lastRun(m).UserTurnOutcome()
}
