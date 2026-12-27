package autofix

import (
	"log"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// defaultMaxUnreviewed applies to settings saved before the limit existed.
const defaultMaxUnreviewed = 5

// capacity is how many issues the next scan can start.
type capacity struct {
	slots int
	// reviewFull: too many finished results wait for the user.
	reviewFull bool
	// dayFull: the daily limit is reached.
	dayFull bool
}

// projectCapacity counts the slots in use. A worktree uses a slot while it
// plans, builds, or waits for an answer. A finished one counts against the
// review limit instead.
func (s *state) projectCapacity(rt *core.Runtime, settings *projects.ProjectAutoFixSettings, live []*projects.Worktree, issues issueState) capacity {
	busy := func(sessionID string) bool {
		return registry.IsSessionActivelyManaged(sessionID) || s.ownsSession(sessionID)
	}
	held := func(sessionID string) bool { return s.heldForUser(rt, settings, sessionID) }
	working, finished := len(issues.starting), 0
	for _, w := range live {
		if w.IssueNumber != nil && issues.starting[*w.IssueNumber] {
			continue // already counted
		}
		if w.IssueNumber != nil && issues.gaveUp[*w.IssueNumber] {
			finished++
			continue
		}
		if w.AutoFixRun.Active() && pipelineEnabled(settings) {
			working++
			continue
		}
		sessions, err := store.LoadSessions(rt, w.ID)
		if err != nil {
			log.Printf("Mr. Robot: failed to load sessions for worktree %s: %v", w.ID, err)
			working++
			continue
		}
		if worktreeIsWorking(sessions.Sessions, busy, held) {
			working++
		} else {
			finished++
		}
	}
	return newCapacity(settings, working, finished, issues.startedToday)
}

func newCapacity(settings *projects.ProjectAutoFixSettings, working, finished int, startedToday uint32) capacity {
	limit := int(settings.MaxUnreviewedWorktrees)
	if limit == 0 {
		limit = defaultMaxUnreviewed
	}
	if finished >= limit {
		return capacity{reviewFull: true}
	}
	slots := max(int(max(settings.MaxParallelWorktrees, 1))-working, 0)
	if daily := settings.MaxIssuesPerDay; daily != 0 {
		if startedToday >= daily {
			return capacity{dayFull: true}
		}
		slots = min(slots, int(daily-startedToday))
	}
	return capacity{slots: slots}
}

// worktreeIsWorking is true while any live session runs, has work queued or
// scheduled, or waits for the user, and before the first run. A plan that
// automatic approval held for the user is a result to review, not work.
func worktreeIsWorking(sessions []model.Session, busy, held func(sessionID string) bool) bool {
	ran := false
	for i := range sessions {
		session := &sessions[i]
		if session.ArchivedAt != nil {
			continue
		}
		if session.TotalRuns != 0 {
			ran = true
		}
		running := session.LastRunStatus != nil &&
			(*session.LastRunStatus == model.RunRunning || *session.LastRunStatus == model.RunResumable)
		if running || (session.WaitingForInput && !held(session.ID)) || len(session.QueuedMessages) != 0 ||
			session.ScheduledWakeup != nil || busy(session.ID) {
			return true
		}
	}
	return !ran
}
