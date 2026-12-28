package queue

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// ScheduleWakeup: Claude's ScheduleWakeup tool asks for a prompt to come
// back after a delay. The wakeup is persisted on the session's metadata and
// kept in an in-process schedule; the background loop calls fireDue every 10
// seconds, which clears it and emits chat:wakeup_fired for the frontend to
// send.

const (
	minDelaySecs = 60
	maxDelaySecs = 3600

	eventWakeupScheduled = "chat:wakeup_scheduled"
	eventWakeupCancelled = "chat:wakeup_cancelled"
	eventWakeupFired     = "chat:wakeup_fired"
)

type wakeupEntry struct {
	sessionID  string
	worktreeID string
	wakeup     model.ScheduledWakeup
}

// schedule holds the pending wakeups ordered by fire time, ties in
// insertion order. At most one per session.
var schedule = struct {
	sync.Mutex
	entries []wakeupEntry
}{}

// WakeupFiredEvent is chat:wakeup_fired.
type WakeupFiredEvent struct {
	SessionID    string `json:"session_id"`
	WorktreeID   string `json:"worktree_id"`
	WorktreePath string `json:"worktree_path"`
	Prompt       string `json:"prompt"`
	ToolCallID   string `json:"tool_call_id"`
	// The mode the turn must use; empty when the session has no saved mode.
	ExecutionMode string `json:"execution_mode,omitempty"`
}

// WakeupScheduledEvent is chat:wakeup_scheduled.
type WakeupScheduledEvent struct {
	SessionID  string                `json:"session_id"`
	WorktreeID string                `json:"worktree_id"`
	Wakeup     model.ScheduledWakeup `json:"wakeup"`
}

// WakeupCancelledEvent is chat:wakeup_cancelled.
type WakeupCancelledEvent struct {
	SessionID  string  `json:"session_id"`
	WorktreeID string  `json:"worktree_id"`
	ToolCallID *string `json:"tool_call_id"`
}

// PendingWakeupEntry is one item of list_pending_wakeups.
type PendingWakeupEntry struct {
	SessionID  string                `json:"session_id"`
	WorktreeID string                `json:"worktree_id"`
	Wakeup     model.ScheduledWakeup `json:"wakeup"`
}

// PersistedWakeup is a wakeup the startup scan read from session metadata.
type PersistedWakeup = PendingWakeupEntry

// ScheduleWakeup implements backend.Queue.
func (service) ScheduleWakeup(rt *core.Runtime, sessionID, worktreeID, toolCallID string, input json.RawMessage) error {
	_, err := scheduleFromToolInput(rt, sessionID, worktreeID, toolCallID, input)
	return err
}

// scheduleFromToolInput reads a ScheduleWakeup tool input, clamps
// delaySeconds to [60, 3600], and schedules it.
func scheduleFromToolInput(rt *core.Runtime, sessionID, worktreeID, toolCallID string, input json.RawMessage) (model.ScheduledWakeup, error) {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(input, &fields)
	// An unsigned integer literal only.
	delayRaw, err := strconv.ParseUint(string(bytes.TrimSpace(fields["delaySeconds"])), 10, 64)
	if err != nil {
		return model.ScheduledWakeup{}, fmt.Errorf("ScheduleWakeup: missing delaySeconds")
	}
	delay := min(max(delayRaw, minDelaySecs), maxDelaySecs)
	if delay != delayRaw {
		log.Printf("ScheduleWakeup: delaySeconds %d clamped to %d (session=%s)", delayRaw, delay, sessionID)
	}
	var prompt string
	if raw := fields["prompt"]; len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &prompt) != nil {
		return model.ScheduledWakeup{}, fmt.Errorf("ScheduleWakeup: missing prompt")
	}
	if strings.TrimSpace(prompt) == "" {
		return model.ScheduledWakeup{}, fmt.Errorf("ScheduleWakeup: prompt is empty")
	}
	var reason string
	_ = json.Unmarshal(fields["reason"], &reason)

	scheduledAt := core.NowSecs()
	wakeup := model.ScheduledWakeup{
		FireAtUnix:      scheduledAt + delay,
		ScheduledAtUnix: scheduledAt,
		DelaySeconds:    delay,
		Prompt:          prompt,
		Reason:          reason,
		ToolCallID:      toolCallID,
	}
	if err := scheduleWakeup(rt, sessionID, worktreeID, wakeup); err != nil {
		return model.ScheduledWakeup{}, err
	}
	return wakeup, nil
}

// scheduleWakeup persists and registers a wakeup, replacing the session's
// previous one (last wins, like /loop ticks).
func scheduleWakeup(rt *core.Runtime, sessionID, worktreeID string, wakeup model.ScheduledWakeup) error {
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		w := wakeup
		m.ScheduledWakeup = &w
	})
	if err != nil {
		return err
	}
	schedule.Lock()
	removeSessionLocked(sessionID)
	insertLocked(wakeupEntry{sessionID: sessionID, worktreeID: worktreeID, wakeup: wakeup})
	schedule.Unlock()

	emit(rt, eventWakeupScheduled, WakeupScheduledEvent{SessionID: sessionID, WorktreeID: worktreeID, Wakeup: wakeup})
	return nil
}

// insertLocked keeps entries ordered by fire time, after equal times.
func insertLocked(e wakeupEntry) {
	i := len(schedule.entries)
	for i > 0 && schedule.entries[i-1].wakeup.FireAtUnix > e.wakeup.FireAtUnix {
		i--
	}
	schedule.entries = slices.Insert(schedule.entries, i, e)
}

// removeSessionLocked drops the session's entries and returns the worktree
// id of the first one ("" when none).
func removeSessionLocked(sessionID string) string {
	hint := ""
	schedule.entries = slices.DeleteFunc(schedule.entries, func(e wakeupEntry) bool {
		if e.sessionID != sessionID {
			return false
		}
		if hint == "" {
			hint = e.worktreeID
		}
		return true
	})
	return hint
}

// cancelWakeup clears the session's pending wakeup (user action or cleanup)
// and returns it, nil when there was none.
func cancelWakeup(rt *core.Runtime, sessionID string) (*model.ScheduledWakeup, error) {
	var cleared *model.ScheduledWakeup
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		cleared, m.ScheduledWakeup = m.ScheduledWakeup, nil
	})
	if err != nil {
		return nil, err
	}
	schedule.Lock()
	worktreeID := removeSessionLocked(sessionID)
	schedule.Unlock()

	if cleared != nil {
		toolCallID := cleared.ToolCallID
		emit(rt, eventWakeupCancelled, WakeupCancelledEvent{SessionID: sessionID, WorktreeID: worktreeID, ToolCallID: &toolCallID})
	}
	return cleared, nil
}

// fireDue fires every wakeup whose time has come: it clears the persisted
// wakeup (unless a newer one replaced it) and emits chat:wakeup_fired.
// background calls it every 10 seconds.
func fireDue(rt *core.Runtime) {
	now := core.NowSecs()
	schedule.Lock()
	n := 0
	for n < len(schedule.entries) && schedule.entries[n].wakeup.FireAtUnix <= now {
		n++
	}
	due := slices.Clone(schedule.entries[:n])
	schedule.entries = slices.Delete(schedule.entries, 0, n)
	schedule.Unlock()
	if len(due) == 0 {
		return
	}
	log.Printf("wakeup::fire_due: firing %d wakeup(s)", len(due))

	for _, e := range due {
		mode := ""
		err := store.WithExistingMetadataMut(rt, e.sessionID, func(m *model.SessionMetadata) {
			if mode = continuationMode(m); mode == "" && m.SelectedExecutionMode != nil {
				mode = *m.SelectedExecutionMode
			}
			if m.ScheduledWakeup != nil && m.ScheduledWakeup.ToolCallID == e.wakeup.ToolCallID {
				m.ScheduledWakeup = nil
			}
		})
		if err != nil {
			log.Printf("wakeup::fire_due: failed to clear persisted wakeup for session=%s: %v", e.sessionID, err)
			continue
		}
		path := worktreePath(rt, e.worktreeID)
		if path == "" {
			log.Printf("wakeup::fire_due: cannot resolve worktree_path for worktree_id=%s, skipping", e.worktreeID)
			continue
		}
		emit(rt, eventWakeupFired, WakeupFiredEvent{
			SessionID: e.sessionID, WorktreeID: e.worktreeID, WorktreePath: path,
			Prompt: e.wakeup.Prompt, ToolCallID: e.wakeup.ToolCallID, ExecutionMode: mode,
		})
	}
}

func worktreePath(rt *core.Runtime, worktreeID string) string {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return ""
	}
	if w := data.FindWorktree(worktreeID); w != nil {
		return w.Path
	}
	return ""
}

// RestoreWakeups puts the wakeups the startup scan read back into the
// schedule and returns how many it added. A session that scheduled a newer
// wakeup since the scan keeps it. Overdue wakeups fire on the next tick,
// which gives the frontend time to subscribe. The chat startup scan calls
// it.
func RestoreWakeups(persisted []PersistedWakeup) int {
	schedule.Lock()
	defer schedule.Unlock()
	restored := 0
	for _, p := range persisted {
		if slices.ContainsFunc(schedule.entries, func(e wakeupEntry) bool { return e.sessionID == p.SessionID }) {
			continue
		}
		insertLocked(wakeupEntry{sessionID: p.SessionID, worktreeID: p.WorktreeID, wakeup: p.Wakeup})
		restored++
	}
	log.Printf("wakeup::restore: restored %d pending wakeup(s)", restored)
	return restored
}

// listPendingWakeups is every scheduled wakeup, soonest first.
func listPendingWakeups() []PendingWakeupEntry {
	schedule.Lock()
	defer schedule.Unlock()
	out := make([]PendingWakeupEntry, 0, len(schedule.entries))
	for _, e := range schedule.entries {
		out = append(out, PendingWakeupEntry{SessionID: e.sessionID, WorktreeID: e.worktreeID, Wakeup: e.wakeup})
	}
	return out
}

func scheduledWakeup(rt *core.Runtime, sessionID string) (*model.ScheduledWakeup, error) {
	m, err := store.LoadMetadata(rt, sessionID)
	if err != nil || m == nil {
		return nil, err
	}
	return m.ScheduledWakeup, nil
}
