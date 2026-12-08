package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

// reset clears all registry state and hooks. Tests in this package do not
// run in parallel, because the registry is process-wide.
func reset(t *testing.T) {
	t.Helper()
	wipe := func() {
		mu.Lock()
		processes = map[string]int{}
		detached = map[string]struct{}{}
		pendingCancels = map[string]struct{}{}
		cancelFlags = map[string]cancelEntry{}
		codexTurns = map[string]codexTurn{}
		codexYolo = map[string]struct{}{}
		activeSends = map[string]uint64{}
		startedSends = map[string]uint64{}
		mu.Unlock()
		loadRuns, markRunCancelled, listSessions = nil, nil, nil
		codexInterrupter, opencodeAborter, hostAborters = nil, nil, nil
	}
	wipe()
	t.Cleanup(wipe)
}

type event struct {
	name    string
	payload map[string]any
}

// recorder subscribes to rt and keeps every event it emits.
type recorder struct {
	mu     sync.Mutex
	events []event
}

func newRuntime(t *testing.T) (*core.Runtime, *recorder) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	rt.Subscribe(func(name string, payload json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(payload, &p)
		rec.mu.Lock()
		rec.events = append(rec.events, event{name, p})
		rec.mu.Unlock()
	})
	return rt, rec
}

func (r *recorder) named(name string) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []map[string]any
	for _, e := range r.events {
		if e.name == name {
			out = append(out, e.payload)
		}
	}
	return out
}

func newFlag() *CancelFlag { return NewCancelFlag(context.Background()) }

// installRuns makes the run loader return runs for every session.
func installRuns(runs SessionRuns) {
	SetRunLoader(func(*core.Runtime, string) (SessionRuns, bool) { return runs, true })
}

func TestRunningSessionsIncludesAllBackendRegistries(t *testing.T) {
	reset(t)
	if !RegisterProcess("claude-session", 4242) {
		t.Fatal("register process")
	}
	if !RegisterCancelFlag("opencode-session", newFlag()) {
		t.Fatal("register flag")
	}
	if !RegisterCodexTurn("codex-session", "thread-1", "turn-1") {
		t.Fatal("register turn")
	}
	want := []string{"claude-session", "codex-session", "opencode-session"}
	if got := RunningSessions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("RunningSessions() = %v, want %v", got, want)
	}
}

func TestSendClaimMarksSessionAsActivelyManaged(t *testing.T) {
	reset(t)
	const id = "send-claim-session"
	if IsSessionActivelyManaged(id) || ActivelyManagedSessions()[id] {
		t.Fatal("managed before claim")
	}
	claim, ok := TryAcquireSendClaim(id)
	if !ok {
		t.Fatal("acquire claim")
	}
	if !IsSessionActivelyManaged(id) || !ActivelyManagedSessions()[id] || !HasActiveSend(id) {
		t.Fatal("claim does not mark session managed")
	}
	if _, ok := TryAcquireSendClaim(id); ok {
		t.Fatal("second claim acquired while first is held")
	}
	claim.Release()
	if IsSessionActivelyManaged(id) || HasActiveSend(id) {
		t.Fatal("managed after release")
	}
}

func TestCancelReleaseLetsANewClaimSurviveTheOldRelease(t *testing.T) {
	reset(t)
	old, ok := TryAcquireSendClaim("race-session")
	if !ok {
		t.Fatal("first claim")
	}
	ReleaseActiveSend("race-session")
	fresh, ok := TryAcquireSendClaim("race-session")
	if !ok {
		t.Fatal("claim after cancel release")
	}
	old.Release() // the cancelled send finishes teardown
	if !HasActiveSend("race-session") {
		t.Fatal("old claim's release freed the new claim")
	}
	fresh.Release()
	fresh.Release()
	if HasActiveSend("race-session") {
		t.Fatal("slot still held")
	}
}

func TestConcurrentSendsGetExactlyOneClaim(t *testing.T) {
	reset(t)
	const senders = 64
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range senders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, ok := TryAcquireSendClaim("contended"); ok {
				wins.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d sends acquired the claim, want 1", wins.Load())
	}
}

func TestOpenCodeSessionIDIsLiveAfterContextUpdate(t *testing.T) {
	reset(t)
	if _, ok := OpenCodeSessionID("oc-session"); ok {
		t.Fatal("id before registration")
	}
	RegisterCancelFlag("oc-session", newFlag())
	if _, ok := OpenCodeSessionID("oc-session"); ok {
		t.Fatal("id before context update")
	}
	UpdateCancelFlagContext("oc-session", "ses_live_123", "/tmp")
	if id, ok := OpenCodeSessionID("oc-session"); !ok || id != "ses_live_123" {
		t.Fatalf("OpenCodeSessionID = %q, %t", id, ok)
	}
}

func TestCodexTurnReturnsRegisteredPair(t *testing.T) {
	reset(t)
	RegisterCodexTurn("codex-session", "thread-1", "turn-1")
	if thread, turn, ok := CodexTurn("codex-session"); !ok || thread != "thread-1" || turn != "turn-1" {
		t.Fatalf("CodexTurn = %q %q %t", thread, turn, ok)
	}
	if _, _, ok := CodexTurn("unknown-session"); ok {
		t.Fatal("turn for unknown session")
	}
	UnregisterCodexTurn("codex-session")
	if _, _, ok := CodexTurn("codex-session"); ok {
		t.Fatal("turn after unregister")
	}
}

func TestCodexYoloAutoApproveToggles(t *testing.T) {
	reset(t)
	SetCodexYoloAutoApprove("s", true)
	if !IsCodexYoloAutoApprove("s") {
		t.Fatal("not enabled")
	}
	SetCodexYoloAutoApprove("s", false)
	if IsCodexYoloAutoApprove("s") {
		t.Fatal("not disabled")
	}
}

func TestOnlyOpenCode2xTurnsMarkedSurvivableLetJeanQuit(t *testing.T) {
	reset(t)
	RegisterCancelFlag("opencode-v2", newFlag())
	if !HasNonsurvivableRunningSessions() {
		t.Fatal("1.x turns die with Jean")
	}
	MarkCancelFlagSurvivable("opencode-v2")
	if HasNonsurvivableRunningSessions() {
		t.Fatal("survivable turn blocks quit")
	}
	RegisterCancelFlag("opencode-v1", newFlag())
	if !HasNonsurvivableRunningSessions() {
		t.Fatal("1.x turn does not block quit")
	}
}

func TestDetachedProcessesDoNotBlockQuit(t *testing.T) {
	reset(t)
	RegisterDetachedProcess("claude", 111)
	if HasNonsurvivableRunningSessions() {
		t.Fatal("detached process blocks quit")
	}
	RegisterProcess("cursor", 222)
	if !HasNonsurvivableRunningSessions() {
		t.Fatal("piped child does not block quit")
	}
}

func TestCleanupSessionRegistrationsClearsOpenCodeFlag(t *testing.T) {
	reset(t)
	RegisterCancelFlag("opencode-session", newFlag())
	if !IsSessionActivelyManaged("opencode-session") {
		t.Fatal("not managed")
	}
	CleanupSessionRegistrations("opencode-session")
	if IsSessionActivelyManaged("opencode-session") {
		t.Fatal("still managed after cleanup")
	}
}

// Regression for #329: after cancel the session must accept a new send at
// once, and the old send's cleanup must not remove the new registration.
func TestCancelledOpenCodeFlagAllowsImmediateResend(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	flag := newFlag()
	RegisterCancelFlag("opencode-session", flag)

	if ok, err := CancelProcess(rt, "opencode-session", "wt"); !ok || err != nil {
		t.Fatalf("CancelProcess = %t, %v", ok, err)
	}
	if !flag.Cancelled() {
		t.Fatal("worker does not see cancel")
	}
	if IsSessionActivelyManaged("opencode-session") {
		t.Fatal("session must accept a new send right after cancel")
	}

	fresh := newFlag()
	if !RegisterCancelFlag("opencode-session", fresh) {
		t.Fatal("register new flag")
	}
	CleanupOwnedSessionRegistrations("opencode-session", 0, flag)
	if !IsSessionActivelyManaged("opencode-session") || fresh.Cancelled() {
		t.Fatal("old cleanup removed or cancelled the new flag")
	}
	CleanupOwnedSessionRegistrations("opencode-session", 0, fresh)
	if IsSessionActivelyManaged("opencode-session") {
		t.Fatal("owned cleanup kept the new flag")
	}
}

func TestCleanupOwnedProcessOnlyRemovesMatchingPID(t *testing.T) {
	reset(t)
	RegisterProcess("session", 111)
	RegisterProcess("session", 222) // a new run replaced the cancelled one

	CleanupOwnedSessionRegistrations("session", 111, nil)
	if !IsProcessRegistered("session", 222) {
		t.Fatal("old run's cleanup removed the new process")
	}
	CleanupOwnedSessionRegistrations("session", 222, nil)
	if IsSessionActivelyManaged("session") {
		t.Fatal("matching cleanup kept the process")
	}

	RegisterProcess("session", 333)
	CleanupOwnedSessionRegistrations("session", 0, nil)
	if !IsProcessRegistered("session", 333) {
		t.Fatal("pid 0 must skip process cleanup")
	}
	CleanupOwnedSessionRegistrations("session", AnyProcess, nil)
	if IsSessionActivelyManaged("session") {
		t.Fatal("AnyProcess kept the process")
	}
}

func TestCleanupOwnedKeepsPendingCancelWhileANewerSendRegisters(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	claim, _ := TryAcquireSendClaim("s")
	defer claim.Release()
	_, _ = CancelProcess(rt, "s", "wt") // queues a pending cancel
	CleanupOwnedSessionRegistrations("s", AnyProcess, nil)
	if !ClearPendingCancel("s") {
		t.Fatal("cleanup dropped the pending cancel of a managed session")
	}
}

func TestOwnedUnregisterKeepsNewerRunRegistration(t *testing.T) {
	reset(t)
	RegisterDetachedProcess("session", 111)
	if !IsProcessRegistered("session", 111) {
		t.Fatal("not registered")
	}
	// Cancel removed the old run, then a new run registered pid 222.
	UnregisterProcess("session")
	RegisterDetachedProcess("session", 222)

	if IsProcessRegistered("session", 111) {
		t.Fatal("old pid still registered")
	}
	UnregisterProcessIfOwned("session", 111)
	if !IsProcessRegistered("session", 222) || HasNonsurvivableRunningSessions() {
		t.Fatal("old tailer removed the new detached entry")
	}
	UnregisterProcessIfOwned("session", 222)
	if IsSessionActivelyManaged("session") {
		t.Fatal("owned unregister kept the entry")
	}
	mu.Lock()
	_, stillDetached := detached["session"]
	mu.Unlock()
	if stillDetached {
		t.Fatal("detached mark left behind")
	}
}

func TestClearPendingCancelLeavesActiveRegistrationsIntact(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	_, _ = CancelProcess(rt, "active-session", "wt") // idle: queues a pending cancel
	if !ClearPendingCancel("active-session") {
		t.Fatal("no pending cancel queued")
	}
	RegisterCancelFlag("active-session", newFlag())
	if ClearPendingCancel("active-session") {
		t.Fatal("pending cancel survived")
	}
	if !IsSessionActivelyManaged("active-session") {
		t.Fatal("clearing pending cancel removed the flag")
	}
}

func TestPendingCancelAppliesToTheNextRegistration(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)

	_, _ = CancelProcess(rt, "oc", "wt")
	flag := newFlag()
	if RegisterCancelFlag("oc", flag) || !flag.Cancelled() {
		t.Fatal("pending cancel did not cancel the new flag")
	}
	if IsSessionActivelyManaged("oc") {
		t.Fatal("cancelled flag was registered")
	}

	interrupted := make(chan [2]string, 1)
	SetCodexInterrupter(func(thread, turn string) error {
		interrupted <- [2]string{thread, turn}
		return nil
	})
	_, _ = CancelProcess(rt, "codex", "wt")
	if RegisterCodexTurn("codex", "th", "tu") {
		t.Fatal("pending cancel did not reject the turn")
	}
	if got := <-interrupted; got != [2]string{"th", "tu"} {
		t.Fatalf("interrupted %v", got)
	}
}

func TestCancelCodexTurnInterruptsAndAnnounces(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	var cancelled []string
	SetRunCanceller(func(_ *core.Runtime, id string) error { cancelled = append(cancelled, id); return nil })
	installRuns(SessionRuns{Runs: []RunInfo{{RunID: "r1", Running: true}}, StatusVersion: 7})
	interrupted := make(chan string, 1)
	SetCodexInterrupter(func(_, turn string) error { interrupted <- turn; return nil })

	RegisterCodexTurn("s", "th", "tu")
	if ok, err := CancelProcess(rt, "s", "wt"); !ok || err != nil {
		t.Fatalf("CancelProcess = %t, %v", ok, err)
	}
	if <-interrupted != "tu" {
		t.Fatal("wrong turn interrupted")
	}
	if _, _, ok := CodexTurn("s"); ok {
		t.Fatal("turn still registered")
	}
	if !reflect.DeepEqual(cancelled, []string{"s"}) {
		t.Fatalf("marked cancelled: %v", cancelled)
	}
	events := rec.named("chat:cancelled")
	if len(events) != 1 || events[0]["run_id"] != "r1" || events[0]["status_version"] != float64(7) ||
		events[0]["session_id"] != "s" || events[0]["worktree_id"] != "wt" {
		t.Fatalf("chat:cancelled = %v", events)
	}
	if len(rec.named("chat:user-turn")) != 0 {
		t.Fatal("registered run must not be withdrawn by the registry")
	}
}

func TestCancelOpenCodeFlagSendsServerAbort(t *testing.T) {
	reset(t)
	rt, _ := newRuntime(t)
	aborted := make(chan [2]string, 1)
	SetOpenCodeAborter(func(id, dir string) { aborted <- [2]string{id, dir} })

	RegisterCancelFlag("s", newFlag())
	UpdateCancelFlagContext("s", "ses_1", "/repo")
	if ok, _ := CancelProcessIfRunning(rt, "s", "wt"); !ok {
		t.Fatal("running flag not cancelled")
	}
	if got := <-aborted; got != [2]string{"ses_1", "/repo"} {
		t.Fatalf("aborted %v", got)
	}
}

func TestCancelledEventOmitsRunFieldsWithoutMetadata(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	RegisterCodexTurn("s", "th", "tu")
	_, _ = CancelProcess(rt, "s", "wt")
	events := rec.named("chat:cancelled")
	if len(events) != 1 {
		t.Fatalf("events = %v", events)
	}
	if _, ok := events[0]["run_id"]; ok {
		t.Fatal("run_id without metadata")
	}
	if _, ok := events[0]["status_version"]; ok {
		t.Fatal("status_version without metadata")
	}
}

func TestCancelIfRunningIgnoresIdleSessions(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	if ok, err := CancelProcessIfRunning(rt, "idle", "wt"); ok || err != nil {
		t.Fatalf("CancelProcessIfRunning = %t, %v", ok, err)
	}
	if ClearPendingCancel("idle") {
		t.Fatal("idle cancel queued a pending cancel")
	}
	rec.mu.Lock()
	n := len(rec.events)
	rec.mu.Unlock()
	if n != 0 {
		t.Fatal("idle cancel emitted events")
	}
}

func TestPendingCancelWithdrawsOnlyTheRunStillPreparing(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	installRuns(SessionRuns{StatusVersion: 3, Runs: []RunInfo{
		{RunID: "done", UserMessageID: "user-done"},
		{RunID: "withdrawn-earlier", UserMessageID: "user-withdrawn-earlier"},
		{RunID: "preparing", UserMessageID: "user-preparing", Running: true},
	}})
	claim, _ := TryAcquireSendClaim("s")
	defer claim.Release()

	if ok, err := CancelProcess(rt, "s", "wt"); !ok || err != nil {
		t.Fatalf("CancelProcess = %t, %v", ok, err)
	}
	turns := rec.named("chat:user-turn")
	want := map[string]any{
		"session_id": "s", "worktree_id": "wt", "run_id": "preparing",
		"user_message_id": "user-preparing", "user_turn": "withdrawn",
		"restore_draft": true, "failed": false, "status_version": float64(3),
	}
	if len(turns) != 1 {
		t.Fatalf("chat:user-turn = %v", turns)
	}
	delete(turns[0], "emitted_at_ms")
	if !reflect.DeepEqual(turns[0], want) {
		t.Fatalf("chat:user-turn = %v, want %v", turns[0], want)
	}

	// An idle session has no running run: nothing to withdraw.
	installRuns(SessionRuns{Runs: []RunInfo{{RunID: "done"}}})
	_, _ = CancelProcess(rt, "idle", "wt")
	if len(rec.named("chat:user-turn")) != 1 {
		t.Fatal("withdrew a finished run")
	}
}

// A send that registered a process and is tearing down is not a pre-start
// cancel: send_chat_message reports its outcome, not the registry.
func TestSendThatRegisteredAProcessIsNotWithdrawn(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	installRuns(SessionRuns{Runs: []RunInfo{{RunID: "r", Running: true}}})

	claim, _ := TryAcquireSendClaim("teardown")
	RegisterProcess("teardown", 1<<30)
	UnregisterProcess("teardown")
	_, _ = CancelProcess(rt, "teardown", "wt")
	if len(rec.named("chat:user-turn")) != 0 {
		t.Fatal("teardown cancel withdrew a started run")
	}
	claim.Release()
	ClearPendingCancel("teardown")

	next, _ := TryAcquireSendClaim("teardown")
	defer next.Release()
	_, _ = CancelProcess(rt, "teardown", "wt")
	if len(rec.named("chat:user-turn")) != 1 {
		t.Fatal("new send's pre-start cancel was not withdrawn")
	}
}

func TestDangerousPIDsAreNeverKilled(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	for _, pid := range []int{0, 1} {
		RegisterProcess("s", pid)
		if _, err := CancelProcess(rt, "s", "wt"); err == nil || err.Error() != fmt.Sprintf("Invalid PID: %d", pid) {
			t.Fatalf("pid %d: err = %v", pid, err)
		}
		if IsSessionActivelyManaged("s") {
			t.Fatal("dangerous pid left registered")
		}
	}
	if len(rec.named("chat:cancelled")) != 0 {
		t.Fatal("dangerous pid announced a cancel")
	}
}

func TestCancelProcessesForWorktreeCancelsEverySession(t *testing.T) {
	reset(t)
	rt, rec := newRuntime(t)
	SetSessionLister(func(_ *core.Runtime, wt string) ([]string, error) {
		if wt != "wt" {
			t.Errorf("listed worktree %q", wt)
		}
		return []string{"a", "b"}, nil
	})
	RegisterCodexTurn("a", "th", "tu")
	CancelProcessesForWorktree(rt, "wt")
	if IsSessionActivelyManaged("a") {
		t.Fatal("session a still running")
	}
	if got := len(rec.named("chat:cancelled")); got != 2 {
		t.Fatalf("chat:cancelled events = %d, want 2", got)
	}
}
