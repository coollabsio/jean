package autofix

import (
	"cmp"
	"errors"
	"fmt"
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

// projectRuntime is one project's scan timing, errors and issue failures.
// persist.go saves it, except the next scan time and the scan guard.
type projectRuntime struct {
	lastScanAt       *uint64
	nextScanAt       uint64
	scheduledWith    string // Snapshot of the settings used for the last scan.
	rateLimitedUntil *uint64
	quotaPausedUntil uint64 // backend usage limit; 0 = never paused
	quotaBackend     string
	lastError        *statusError
	failedIssues     map[uint32]*failedIssue
	scanning         bool
	lastScanSummary  *string
	activity         []activity // newest first
}

func (p *projectRuntime) quotaPaused(now uint64) bool { return now < p.quotaPausedUntil }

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
	effort       *string // nil = medium
	provider     *string // Claude custom CLI profile name (nil = Anthropic direct)
	attempts     uint32  // failed yolo start attempts so far
	issueNumber  *uint32
	openPR       bool // review the build and open a draft pull request
}

type startingKey struct {
	projectID   string
	issueNumber uint32
}

// failures returns the failed issues by issue number.
func (p *projectRuntime) failures() []failedIssue {
	failed := make([]failedIssue, 0, len(p.failedIssues))
	for _, failure := range p.failedIssues {
		failed = append(failed, *failure)
	}
	slices.SortFunc(failed, func(a, b failedIssue) int { return cmp.Compare(a.IssueNumber, b.IssueNumber) })
	return failed
}

// state is all of Mr. Robot's runtime state, behind one lock.
type state struct {
	saveMu    sync.Mutex // serializes save; taken before mu
	lastSaved []byte     // guarded by saveMu

	mu       sync.Mutex
	projects map[string]*projectRuntime
	pending  map[string]pendingYolo // by session id
	inFlight map[string]bool        // sessions with a turn that Mr. Robot is sending
	// interrupted are turns that a usage limit stopped, by session id.
	interrupted map[string]interruptedTurn
	verdicts    map[string]cachedVerdict // by session id
	pipelines   map[string]bool          // worktrees with a running step
	// starting are issues whose worktree/session start is in progress.
	// Worktrees are persisted only after `git worktree add` finishes, so
	// without this a scan during creation would start the same issue twice.
	starting map[startingKey]bool
}

func newState() *state {
	return &state{
		projects:    map[string]*projectRuntime{},
		pending:     map[string]pendingYolo{},
		inFlight:    map[string]bool{},
		interrupted: map[string]interruptedTurn{},
		verdicts:    map[string]cachedVerdict{},
		pipelines:   map[string]bool{},
		starting:    map[startingKey]bool{},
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
	if p.quotaPaused(core.NowSecs()) {
		return fmt.Errorf("Waiting for the %s usage limit to reset", p.quotaBackend)
	}
	p.nextScanAt = 0
	return nil
}

// beginScanIfDue marks the project scanning and schedules the next scan when
// it is due.
func (s *state) beginScanIfDue(projectID string, settings *projects.ProjectAutoFixSettings) bool {
	// The persisted form compares label and model values across project reloads.
	encoded, _ := settings.MarshalJSON()
	current := string(encoded)
	now := core.NowSecs()
	interval := max(settings.IntervalMinutes, 1) * 60
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.project(projectID)
	if p.scanning || p.quotaPaused(now) || (p.rateLimitedUntil != nil && now < *p.rateLimitedUntil) {
		return false
	}
	// A settings change can skip the old interval only once.
	if now < p.nextScanAt && (p.scheduledWith == "" || p.scheduledWith == current) {
		return false
	}
	p.scheduledWith = current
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
// are retried. It also ends a usage limit pause.
func (s *state) clearFailures(projectID string) {
	s.mu.Lock()
	p := s.project(projectID)
	clear(p.failedIssues)
	p.lastError = nil
	if p.quotaPaused(core.NowSecs()) {
		p.quotaPausedUntil = 0
		p.nextScanAt = 0
	}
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
	st := status{
		LastScanAt:          clonePtr(p.lastScanAt),
		FailedIssues:        p.failures(),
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
	if p.quotaPaused(now) {
		st.QuotaPausedUntil = core.Ptr(p.quotaPausedUntil)
		st.QuotaBackend = p.quotaBackend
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

// claimStarting returns false when the issue is already starting.
func (s *state) claimStarting(key startingKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starting[key] {
		return false
	}
	s.starting[key] = true
	return true
}

func (s *state) releaseStarting(key startingKey) {
	s.mu.Lock()
	delete(s.starting, key)
	s.mu.Unlock()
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

// dropPendingYolo returns false when the session was not pending.
func (s *state) dropPendingYolo(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.pending[sessionID]
	delete(s.pending, sessionID)
	return ok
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

// markInFlight keeps the session in its slot while Mr. Robot sends a turn.
func (s *state) markInFlight(sessionID string) {
	s.mu.Lock()
	s.inFlight[sessionID] = true
	s.mu.Unlock()
}

// ownsSession is true while Mr. Robot is about to send a turn.
func (s *state) ownsSession(sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, interrupted := s.interrupted[sessionID]
	return interrupted || s.inFlight[sessionID]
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
