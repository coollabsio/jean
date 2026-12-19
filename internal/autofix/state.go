package autofix

import (
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

const (
	// maxAttempts is the start/recovery/yolo attempts per issue or session
	// before Mr. Robot gives up.
	maxAttempts uint32 = 3
	// activityLimit bounds each project's activity history.
	activityLimit = 30
)

// projectRuntime is one project's scan timing, errors and issue failures. In
// memory only: a restart clears it, which also gives failed issues a fresh
// set of attempts.
type projectRuntime struct {
	lastScanAt       *uint64
	nextScanAt       uint64
	scheduledWith    string // settings JSON that nextScanAt was computed from
	rateLimitedUntil *uint64
	lastError        *statusError
	failedIssues     map[uint32]*failedIssue
	scanning         bool
	lastScanSummary  *string
	activity         []activity // newest first
}

// pendingYolo is a planning session waiting for its plan, to be approved and
// run with Full access.
type pendingYolo struct {
	projectID    string
	projectName  string
	worktreeID   string
	worktreePath string
	sessionID    string
	backend      string
	model        *string
	provider     *string // Claude custom CLI profile name (nil = Anthropic direct)
	attempts     uint32  // failed yolo start attempts so far
}

type startingKey struct {
	projectID   string
	issueNumber uint32
}

// state is all of Mr. Robot's in-memory state, behind one lock.
type state struct {
	mu       sync.Mutex
	projects map[string]*projectRuntime
	pending  map[string]pendingYolo // by session id
	inFlight map[string]bool        // sessions whose yolo start is running
	// starting are issues whose worktree/session start is in progress.
	// Worktrees are persisted only after `git worktree add` finishes, so
	// without this a scan during creation would start the same issue twice.
	starting map[startingKey]bool
}

func newState() *state {
	return &state{
		projects: map[string]*projectRuntime{},
		pending:  map[string]pendingYolo{},
		inFlight: map[string]bool{},
		starting: map[startingKey]bool{},
	}
}

// project returns the project's runtime, creating it. Callers hold s.mu.
func (s *state) project(projectID string) *projectRuntime {
	p := s.projects[projectID]
	if p == nil {
		p = &projectRuntime{failedIssues: map[uint32]*failedIssue{}}
		s.projects[projectID] = p
	}
	return p
}

func (s *state) recordActivity(projectID, message string, issueNumber *uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	p.activity = slices.Insert(p.activity, 0, activity{At: core.NowSecs(), Message: message, IssueNumber: issueNumber})
	if len(p.activity) > activityLimit {
		p.activity = p.activity[:activityLimit]
	}
}

// requestScan makes the next scheduler tick scan the project, without
// bypassing the scan guard or the rate limit.
func (s *state) requestScan(projectID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	if p.scanning {
		return errors.New("A scan is already running")
	}
	if p.rateLimitedUntil != nil && *p.rateLimitedUntil > core.NowSecs() {
		return errors.New("Waiting for the GitHub rate limit to reset")
	}
	p.nextScanAt = 0
	return nil
}

// beginScanIfDue marks the project scanning and schedules the next scan when
// it is due.
func (s *state) beginScanIfDue(projectID string, settings *projects.ProjectAutoFixSettings) bool {
	now := core.NowSecs()
	interval := max(settings.IntervalMinutes, 1) * 60
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	// Changed settings make the project due, so a new interval or filter
	// applies on the next tick instead of after the old schedule. The rate
	// limit still holds.
	current, _ := json.Marshal(settings)
	changed := p.scheduledWith != "" && p.scheduledWith != string(current)
	limited := p.rateLimitedUntil != nil && *p.rateLimitedUntil > now
	if p.scanning || (now < p.nextScanAt && (!changed || limited)) {
		return false
	}
	p.scheduledWith = string(current)
	p.scanning = true
	p.lastScanAt = &now
	p.nextScanAt = now + interval
	return true
}

// endScan releases the scan guard.
func (s *state) endScan(projectID string) {
	s.mu.Lock()
	s.project(projectID).scanning = false
	s.mu.Unlock()
}

func (s *state) setScanSummary(projectID, summary string) {
	s.mu.Lock()
	p := s.project(projectID)
	p.lastScanSummary = &summary
	p.lastError = nil
	s.mu.Unlock()
}

func (s *state) recordProjectError(projectID, message string) {
	s.recordActivity(projectID, message, nil)
	s.mu.Lock()
	s.project(projectID).lastError = &statusError{Message: message, At: core.NowSecs()}
	s.mu.Unlock()
}

func (s *state) recordIssueFailure(projectID string, issueNumber uint32, errText string) {
	s.recordActivity(projectID, "Start failed: "+errText, &issueNumber)
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	failure := p.failedIssues[issueNumber]
	if failure == nil {
		failure = &failedIssue{IssueNumber: issueNumber}
		p.failedIssues[issueNumber] = failure
	}
	failure.Attempts++
	failure.Error = errText
	failure.FailedAt = core.NowSecs()
	failure.GaveUp = failure.Attempts >= maxAttempts
}

func (s *state) clearIssueFailure(projectID string, issueNumber uint32) {
	s.mu.Lock()
	delete(s.project(projectID).failedIssues, issueNumber)
	s.mu.Unlock()
}

func (s *state) gaveUpIssues(projectID string) map[uint32]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uint32]bool{}
	for n, failure := range s.project(projectID).failedIssues {
		if failure.GaveUp {
			out[n] = true
		}
	}
	return out
}

func (s *state) deferForRateLimit(projectID string, until uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	p.rateLimitedUntil = &until
	p.nextScanAt = max(p.nextScanAt, until)
}

// clearFailures forgets failed issues and the last error so failed issues
// are retried.
func (s *state) clearFailures(projectID string) {
	s.mu.Lock()
	p := s.project(projectID)
	clear(p.failedIssues)
	p.lastError = nil
	s.mu.Unlock()
	s.recordActivity(projectID, "Failed issues cleared for retry", nil)
}

// status snapshots the project's runtime. ActiveNow is left true: the
// command fills it from the project's active hours.
func (s *state) status(projectID string) status {
	now := core.NowSecs()
	s.mu.Lock()
	defer s.mu.Unlock()
	pendingCount := 0
	for _, entry := range s.pending {
		if entry.projectID == projectID {
			pendingCount++
		}
	}
	starting := []uint32{}
	for key := range s.starting {
		if key.projectID == projectID {
			starting = append(starting, key.issueNumber)
		}
	}
	slices.Sort(starting)
	p := s.project(projectID)
	failed := make([]failedIssue, 0, len(p.failedIssues))
	for _, failure := range p.failedIssues {
		failed = append(failed, *failure)
	}
	slices.SortFunc(failed, func(a, b failedIssue) int { return cmp.Compare(a.IssueNumber, b.IssueNumber) })
	st := status{
		LastScanAt:          clonePtr(p.lastScanAt),
		FailedIssues:        failed,
		StartingIssues:      starting,
		PendingYoloSessions: pendingCount,
		Scanning:            p.scanning,
		ActiveNow:           true,
		LastScanSummary:     clonePtr(p.lastScanSummary),
		Activity:            append([]activity{}, p.activity...),
	}
	if p.lastScanAt != nil {
		next := p.nextScanAt
		st.NextScanAt = &next
	}
	if p.rateLimitedUntil != nil && *p.rateLimitedUntil > now {
		st.RateLimitedUntil = clonePtr(p.rateLimitedUntil)
	}
	if p.lastError != nil {
		e := *p.lastError
		st.LastError = &e
	}
	return st
}

func (s *state) startingIssues(projectID string) map[uint32]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uint32]bool{}
	for key := range s.starting {
		if key.projectID == projectID {
			out[key.issueNumber] = true
		}
	}
	return out
}

func (s *state) setStarting(key startingKey, on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on {
		s.starting[key] = true
	} else {
		delete(s.starting, key)
	}
}

// queueYolo queues a session for automatic plan approval and yolo. It
// returns false when the session is already queued or its yolo start is in
// flight.
func (s *state) queueYolo(entry pendingYolo) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlight[entry.sessionID] {
		return false
	}
	if _, ok := s.pending[entry.sessionID]; ok {
		return false
	}
	s.pending[entry.sessionID] = entry
	return true
}

// requeueYolo puts a failed yolo start back for another attempt.
func (s *state) requeueYolo(entry pendingYolo) {
	s.mu.Lock()
	s.pending[entry.sessionID] = entry
	s.mu.Unlock()
}

func (s *state) pendingYolo(sessionID string) (pendingYolo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.pending[sessionID]
	return entry, ok
}

func (s *state) pendingSessionIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.pending))
	for id := range s.pending {
		ids = append(ids, id)
	}
	return ids
}

func (s *state) dropPendingYolo(sessionID string) {
	s.mu.Lock()
	delete(s.pending, sessionID)
	s.mu.Unlock()
}

// claimYolo moves a pending session to in flight. It returns false when the
// session is no longer pending or another start already claimed it.
func (s *state) claimYolo(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.pending[sessionID]; !ok || s.inFlight[sessionID] {
		return false
	}
	delete(s.pending, sessionID)
	s.inFlight[sessionID] = true
	return true
}

func (s *state) releaseYolo(sessionID string) {
	s.mu.Lock()
	delete(s.inFlight, sessionID)
	s.mu.Unlock()
}

func (s *state) isYoloWatched(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, pending := s.pending[sessionID]
	return pending && !s.inFlight[sessionID]
}

func (s *state) clearPendingForWorktrees(worktreeIDs map[string]bool) {
	if len(worktreeIDs) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range s.pending {
		if worktreeIDs[entry.worktreeID] {
			delete(s.pending, id)
		}
	}
}

func (s *state) clearPendingForProject(projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, entry := range s.pending {
		if entry.projectID == projectID {
			delete(s.pending, id)
		}
	}
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
