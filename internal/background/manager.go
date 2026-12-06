package background

import (
	"context"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// timing holds the intervals of jean-core/src/background_tasks/mod.rs. Tests
// shrink them.
type timing struct {
	gitPoll           time.Duration // GIT_POLL_INTERVAL
	minLocalDebounce  time.Duration // MIN_LOCAL_POLL_DEBOUNCE
	changeCheck       time.Duration // LOCAL_CHANGE_CHECK_INTERVAL
	remotePoll        time.Duration // REMOTE_POLL_INTERVAL
	remoteTick        time.Duration // REMOTE_LOOP_TICK
	gitSweep          time.Duration // GIT_SWEEP_POLL_INTERVAL
	prSweep           time.Duration // DEFAULT_SWEEP_POLL_INTERVAL
	usagePoll         time.Duration // DEFAULT_USAGE_POLL_INTERVAL
	cleanupPoll       time.Duration // DEFAULT_CLEANUP_POLL_INTERVAL
	wakeupPoll        time.Duration // DEFAULT_WAKEUP_POLL_INTERVAL
	postPushFirst     time.Duration // POST_PUSH_FIRST_CHECK_SECS
	postPushRetry     time.Duration // POST_PUSH_RETRY_SECS
	postPushMaxChecks int           // POST_PUSH_MAX_CHECKS
}

var defaultTiming = timing{
	gitPoll:           10 * time.Second,
	minLocalDebounce:  10 * time.Second,
	changeCheck:       time.Second,
	remotePoll:        30 * time.Second,
	remoteTick:        5 * time.Second,
	gitSweep:          120 * time.Second,
	prSweep:           300 * time.Second,
	usagePoll:         300 * time.Second,
	cleanupPoll:       3600 * time.Second,
	wakeupPoll:        10 * time.Second,
	postPushFirst:     3 * time.Second,
	postPushRetry:     5 * time.Second,
	postPushMaxChecks: 4,
}

const (
	// Each git status runs ~8-10 git subprocesses; more workers risk fd exhaustion.
	gitSweepWorkers = 4
	// Kept low so a sweep does not burst the GitHub quota.
	prSweepWorkers = 2
)

// pollers are the git, GitHub and usage calls the loops make. Tests replace them.
type pollers struct {
	fingerprint  func(path string) projects.LocalChangeFingerprint
	branchStatus func(projects.ActiveWorktreeInfo) (*projects.GitBranchStatus, error)
	fetchRemotes func(projects.ActiveWorktreeInfo) bool
	prStatus     func(rt *core.Runtime, path string, prNumber uint32, prURL, worktreeID string) (github.PRStatus, error)
	refreshUsage func(ctx context.Context, rt *core.Runtime)
}

var defaultPollers = pollers{
	fingerprint:  projects.GetLocalChangeFingerprint,
	branchStatus: projects.TryGetBranchStatus,
	fetchRemotes: projects.FetchBranchRemotes,
	prStatus:     github.GetPRStatus,
	refreshUsage: refreshUsageCaches,
}

// nativeClient is the desktop window (Rust UiClient::Native). WebSocket
// connections are "ws:<n>" (UiClient::Ws).
const nativeClient core.ClientID = "native"

// Manager is Rust's BackgroundTaskManager: a local loop (git status of the
// focused clients' worktrees, change checks, sweeps, periodic jobs) and a
// remote loop (git fetch, PR status), so network work never delays local status.
type Manager struct {
	t timing
	p pollers

	rt      *core.Runtime // set by start; read by loops and sweeps
	stopCh  chan struct{}
	loops   sync.WaitGroup
	jobs    sync.WaitGroup // sweeps and periodic jobs
	running bool

	mu sync.Mutex
	// focusReported is false until a client reports focus: polling runs before
	// any UI reports (headless server with no UI yet), as Rust FocusState::Unreported.
	focusReported bool
	focused       map[core.ClientID]bool
	active        map[core.ClientID]projects.ActiveWorktreeInfo
	lastLocal     map[string]time.Time
	lastRemote    map[string]time.Time
	prWorktrees   []projects.ActiveWorktreeInfo
	allWorktrees  []projects.ActiveWorktreeInfo
	wakeCh        chan struct{} // closed and replaced to wake both loops

	// isFocused caches anyFocused() for the loops; written under mu.
	isFocused       atomic.Bool
	immediateLocal  atomic.Bool
	immediateRemote atomic.Bool

	prSweepInFlight  atomic.Bool
	gitSweepInFlight atomic.Bool
	usageInFlight    atomic.Bool

	// Owned by the local loop goroutine.
	lastPRSweep, lastGitSweep, lastUsage, lastCleanup, lastWakeup time.Time
}

func newManager(t timing, p pollers) *Manager {
	m := &Manager{
		t:          t,
		p:          p,
		focused:    map[core.ClientID]bool{},
		active:     map[core.ClientID]projects.ActiveWorktreeInfo{},
		lastLocal:  map[string]time.Time{},
		lastRemote: map[string]time.Time{},
		wakeCh:     make(chan struct{}),
	}
	m.isFocused.Store(true)
	return m
}

// start launches both loops. A second call is a no-op.
func (m *Manager) start(rt *core.Runtime) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.rt = rt
	m.stopCh = make(chan struct{})
	m.mu.Unlock()

	now := time.Now()
	// Usage and cleanup wait a full interval (startup already ran a cleanup);
	// the wakeup tick fires at once so wakeups due while closed run.
	m.lastUsage, m.lastCleanup = now, now
	m.loops.Add(2)
	go m.localLoop()
	go m.remoteLoop()
}

// stop ends both loops and waits for them. Running sweeps finish on their own.
func (m *Manager) stop() {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	m.running = false
	close(m.stopCh)
	m.mu.Unlock()
	m.loops.Wait()
}

func (m *Manager) stopped() bool {
	select {
	case <-m.stopCh:
		return true
	default:
		return false
	}
}

func (m *Manager) notify() {
	m.mu.Lock()
	close(m.wakeCh)
	m.wakeCh = make(chan struct{})
	m.mu.Unlock()
}

func (m *Manager) wait(d time.Duration) {
	m.mu.Lock()
	ch := m.wakeCh
	m.mu.Unlock()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-m.stopCh:
	}
}

func elapsed(now, last time.Time, interval time.Duration) bool {
	return last.IsZero() || now.Sub(last) >= interval
}

// ---------------------------------------------------------------------------
// Focus and selection
// ---------------------------------------------------------------------------

func (m *Manager) clientFocused(c core.ClientID) bool {
	return !m.focusReported || m.focused[c]
}

func (m *Manager) anyFocused() bool {
	return !m.focusReported || len(m.focused) > 0
}

// targets are the active worktrees of focused clients, one per worktree id,
// sorted by id. They get fast polling; the sweeps cover the rest. Holds mu.
func (m *Manager) targetsLocked() []projects.ActiveWorktreeInfo {
	var out []projects.ActiveWorktreeInfo
	for c, info := range m.active {
		if m.clientFocused(c) {
			out = append(out, info)
		}
	}
	slices.SortFunc(out, func(a, b projects.ActiveWorktreeInfo) int { return strings.Compare(a.WorktreeID, b.WorktreeID) })
	return slices.CompactFunc(out, func(a, b projects.ActiveWorktreeInfo) bool { return a.WorktreeID == b.WorktreeID })
}

func (m *Manager) targets() []projects.ActiveWorktreeInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.targetsLocked()
}

// sweepCandidates are the worktrees not fast-polled.
func sweepCandidates(worktrees, targets []projects.ActiveWorktreeInfo) []projects.ActiveWorktreeInfo {
	var out []projects.ActiveWorktreeInfo
	for _, w := range worktrees {
		if !slices.ContainsFunc(targets, func(t projects.ActiveWorktreeInfo) bool { return t.WorktreeID == w.WorktreeID }) {
			out = append(out, w)
		}
	}
	return out
}

// SetClientFocus records a client's window focus. Polling pauses once every
// reporting client has blurred.
func (m *Manager) SetClientFocus(c core.ClientID, focused bool) {
	m.updateFocus(func() {
		m.focusReported = true
		if focused {
			m.focused[c] = true
		} else {
			delete(m.focused, c)
		}
	})
}

// RemoveClient forgets a client that went away: its focus and its worktree.
func (m *Manager) RemoveClient(c core.ClientID) {
	m.updateFocus(func() {
		delete(m.focused, c)
		delete(m.active, c)
	})
}

// updateFocus applies change; a worktree that just became a fast-poll target
// (its client regained focus) polls at once unless it polled very recently.
func (m *Manager) updateFocus(change func()) {
	m.mu.Lock()
	before := m.targetsLocked()
	change()
	now := time.Now()
	for _, t := range m.targetsLocked() {
		if slices.ContainsFunc(before, func(b projects.ActiveWorktreeInfo) bool { return b.WorktreeID == t.WorktreeID }) {
			continue
		}
		if elapsed(now, m.lastLocal[t.WorktreeID], m.t.minLocalDebounce) {
			m.immediateLocal.Store(true)
		}
		if elapsed(now, m.lastRemote[t.WorktreeID], m.t.remotePoll) {
			m.immediateRemote.Store(true)
		}
	}
	m.isFocused.Store(m.anyFocused())
	m.mu.Unlock()
	m.notify()
}

// SetActiveWorktree sets the worktree client selected, or clears it with nil.
// Selecting one triggers an immediate local poll.
func (m *Manager) SetActiveWorktree(c core.ClientID, info *projects.ActiveWorktreeInfo) {
	m.mu.Lock()
	if info != nil {
		m.active[c] = *info
		m.immediateLocal.Store(true)
	} else {
		delete(m.active, c)
	}
	m.mu.Unlock()
	m.notify()
}

// TriggerImmediatePoll bypasses the local interval and debounce.
func (m *Manager) TriggerImmediatePoll() {
	m.immediateLocal.Store(true)
	m.notify()
}

// TriggerImmediateRemotePoll bypasses the remote interval.
func (m *Manager) TriggerImmediateRemotePoll() {
	m.immediateRemote.Store(true)
	m.notify()
}

// SetPRWorktrees sets the worktrees with open PRs the PR sweep refreshes.
func (m *Manager) SetPRWorktrees(ws []projects.ActiveWorktreeInfo) {
	m.mu.Lock()
	m.prWorktrees = ws
	m.mu.Unlock()
	m.notify()
}

// SetAllWorktrees sets the worktrees the git sweep and change checks cover.
func (m *Manager) SetAllWorktrees(ws []projects.ActiveWorktreeInfo) {
	m.mu.Lock()
	m.allWorktrees = ws
	m.mu.Unlock()
	m.notify()
}

// ---------------------------------------------------------------------------
// Loops
// ---------------------------------------------------------------------------

func (m *Manager) localLoop() {
	defer m.loops.Done()
	fingerprints := map[string]projects.LocalChangeFingerprint{}
	for !m.stopped() {
		m.runPeriodicJobs(time.Now())

		if !m.isFocused.Load() {
			m.wait(m.t.wakeupPoll)
			continue
		}

		targets := m.targets()
		// Consume the request even without targets, or the loop spins.
		immediate := m.immediateLocal.Swap(false)
		now := time.Now()
		for _, info := range targets {
			m.mu.Lock()
			last := m.lastLocal[info.WorktreeID]
			m.mu.Unlock()
			due := immediate || elapsed(now, last, m.t.gitPoll)
			if m.pollLocalStatus(info, due, fingerprints) {
				m.mu.Lock()
				m.lastLocal[info.WorktreeID] = now
				m.mu.Unlock()
			}
		}

		// Other worktrees refresh as soon as their git files change (a commit
		// by an agent or a terminal). The first check records the baseline.
		m.mu.Lock()
		background := sweepCandidates(m.allWorktrees, targets)
		prCandidates := sweepCandidates(m.prWorktrees, targets)
		m.mu.Unlock()
		for id := range fingerprints {
			has := func(w projects.ActiveWorktreeInfo) bool { return w.WorktreeID == id }
			if !slices.ContainsFunc(targets, has) && !slices.ContainsFunc(background, has) {
				delete(fingerprints, id)
			}
		}
		for _, info := range background {
			if _, ok := fingerprints[info.WorktreeID]; !ok {
				fingerprints[info.WorktreeID] = m.p.fingerprint(info.WorktreePath)
				continue
			}
			m.pollLocalStatus(info, false, fingerprints)
		}

		// Sweeps run on their own goroutines so fast polling never waits.
		now = time.Now()
		if elapsed(now, m.lastPRSweep, m.t.prSweep) {
			prCandidates = slices.DeleteFunc(prCandidates, func(w projects.ActiveWorktreeInfo) bool { return w.PRNumber == nil || w.PRURL == nil })
			if m.spawnJob(&m.prSweepInFlight, func() { m.sweepPRStatus(prCandidates) }) {
				m.lastPRSweep = now
			}
		}
		if elapsed(now, m.lastGitSweep, m.t.gitSweep) {
			if m.spawnJob(&m.gitSweepInFlight, func() { m.sweepGitStatus(background) }) {
				m.lastGitSweep = now
			}
		}

		if m.stopped() || !m.isFocused.Load() || m.immediateLocal.Load() {
			continue
		}
		m.wait(m.t.changeCheck)
	}
}

func (m *Manager) remoteLoop() {
	defer m.loops.Done()
	for !m.stopped() {
		if !m.isFocused.Load() {
			m.wait(m.t.remoteTick)
			continue
		}
		targets := m.targets()
		immediate := m.immediateRemote.Swap(false)
		for _, info := range targets {
			now := time.Now()
			m.mu.Lock()
			due := immediate || elapsed(now, m.lastRemote[info.WorktreeID], m.t.remotePoll)
			if due {
				m.lastRemote[info.WorktreeID] = now
			}
			m.mu.Unlock()
			if due {
				m.pollRemote(info)
			}
		}
		if m.stopped() || m.immediateRemote.Load() {
			continue
		}
		m.wait(m.t.remoteTick)
	}
}

// runPeriodicJobs starts the usage refresh, combined-context cleanup and
// wakeup tick when due. They run whatever the focus.
func (m *Manager) runPeriodicJobs(now time.Time) {
	if elapsed(now, m.lastUsage, m.t.usagePoll) && !m.usageInFlight.Load() {
		m.lastUsage = now
		m.spawnJob(&m.usageInFlight, func() { m.p.refreshUsage(context.Background(), m.rt) })
	}
	if elapsed(now, m.lastCleanup, m.t.cleanupPoll) {
		m.lastCleanup = now
		m.spawnJob(nil, func() {
			if _, err := store.CleanupOrphanedCombinedContexts(m.rt); err != nil {
				log.Printf("Background combined-context cleanup failed: %v", err)
			}
		})
	}
	if elapsed(now, m.lastWakeup, m.t.wakeupPoll) {
		m.lastWakeup = now
		if fn := hooks.wakeupFirer.Load(); fn != nil {
			m.spawnJob(nil, func() { (*fn)(m.rt) })
		}
	}
}

// spawnJob runs fn on its own goroutine unless inFlight shows the previous run
// is still going. A nil inFlight never skips.
func (m *Manager) spawnJob(inFlight *atomic.Bool, fn func()) bool {
	if inFlight != nil && inFlight.Swap(true) {
		return false
	}
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		if inFlight != nil {
			defer inFlight.Store(false)
		}
		fn()
	}()
	return true
}

// pollLocalStatus recomputes a worktree's git status when due, or when its
// git files changed since the last computed status. True when it computed one.
func (m *Manager) pollLocalStatus(info projects.ActiveWorktreeInfo, due bool, fps map[string]projects.LocalChangeFingerprint) bool {
	fp := m.p.fingerprint(info.WorktreePath)
	if prev, ok := fps[info.WorktreeID]; !due && ok && prev == fp {
		return false
	}
	status, err := m.p.branchStatus(info)
	switch {
	case err != nil:
		log.Printf("Failed to get git status for %s: %v", info.WorktreeID, err)
	case status == nil:
		// Another path is computing it, maybe from before this change. Leave
		// the fingerprint stale so the next check retries.
		if due {
			delete(fps, info.WorktreeID)
		}
		return false
	default:
		m.emitGitStatus(status)
	}
	fps[info.WorktreeID] = fp
	return true
}

// pollRemote fetches a fast-poll target's base and push branches, then
// refreshes its PR status when it has a PR.
func (m *Manager) pollRemote(info projects.ActiveWorktreeInfo) {
	if m.p.fetchRemotes(info) {
		// Fetched refs change ahead/behind; the local loop recomputes them.
		m.TriggerImmediatePoll()
	}
	if info.PRNumber == nil || info.PRURL == nil {
		return
	}
	status, err := m.p.prStatus(m.rt, info.WorktreePath, *info.PRNumber, *info.PRURL, info.WorktreeID)
	if err != nil {
		log.Printf("Failed to get PR status for #%d: %v", *info.PRNumber, err)
		return
	}
	m.emitPRStatus(status)
}

func (m *Manager) sweepGitStatus(worktrees []projects.ActiveWorktreeInfo) {
	forEachBounded(worktrees, gitSweepWorkers, func(w projects.ActiveWorktreeInfo) {
		m.p.fetchRemotes(w)
		status, err := m.p.branchStatus(w)
		switch {
		case err != nil:
			log.Printf("Git sweep: failed git status for %s: %v", w.WorktreeID, err)
		case status != nil:
			m.emitGitStatus(status)
		}
	})
}

func (m *Manager) sweepPRStatus(worktrees []projects.ActiveWorktreeInfo) {
	forEachBounded(worktrees, prSweepWorkers, func(w projects.ActiveWorktreeInfo) {
		status, err := m.p.prStatus(m.rt, w.WorktreePath, *w.PRNumber, *w.PRURL, w.WorktreeID)
		if err != nil {
			log.Printf("Sweep: failed PR status for #%d: %v", *w.PRNumber, err)
			return
		}
		m.emitPRStatus(status)
	})
}

// forEachBounded runs f over items on at most workers goroutines and returns
// when all finish.
func forEachBounded[T any](items []T, workers int, f func(T)) {
	n := min(max(workers, 1), len(items))
	queue := make(chan T)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			for item := range queue {
				f(item)
			}
		})
	}
	for _, item := range items {
		queue <- item
	}
	close(queue)
	wg.Wait()
}

// refreshPRStatusAfterPush checks a PR after a push: GitHub computes
// `mergeable` in the background, so check again until it is known.
func (m *Manager) refreshPRStatusAfterPush(rt *core.Runtime, worktreeID, worktreePath string, prNumber uint32, prURL string) {
	m.jobs.Go(func() {
		time.Sleep(m.t.postPushFirst)
		for attempt := 1; attempt <= m.t.postPushMaxChecks; attempt++ {
			status, err := m.p.prStatus(rt, worktreePath, prNumber, prURL, worktreeID)
			if err != nil {
				log.Printf("Post-push: failed PR status for #%d: %v", prNumber, err)
				return
			}
			known := status.Mergeable == nil || *status.Mergeable != github.Unknown
			emitPRStatus(rt, status)
			if known {
				return
			}
			if attempt < m.t.postPushMaxChecks {
				time.Sleep(m.t.postPushRetry)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// Events
// ---------------------------------------------------------------------------

func (m *Manager) emitGitStatus(status *projects.GitBranchStatus) {
	if err := m.rt.Emit("git:status-update", status); err != nil {
		log.Printf("Failed to emit git:status-update event: %v", err)
	}
}

func (m *Manager) emitPRStatus(status github.PRStatus) { emitPRStatus(m.rt, status) }

// emitPRStatus sends pr:status-update, then cleans up the worktree when its PR
// was merged (the installed hook checks the user's setting).
func emitPRStatus(rt *core.Runtime, status github.PRStatus) {
	if err := rt.Emit("pr:status-update", status); err != nil {
		log.Printf("Failed to emit pr:status-update event: %v", err)
		return
	}
	if status.DisplayStatus != github.DisplayMerged {
		return
	}
	if fn := hooks.mergedPRCleanup.Load(); fn != nil {
		go func() {
			if err := (*fn)(rt, status.WorktreeID, status.PRNumber); err != nil {
				log.Printf("Failed to clean up worktree %s after PR merge: %v", status.WorktreeID, err)
			}
		}()
	}
}
