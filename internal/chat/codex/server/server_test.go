package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	clicodex "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
)

func session(threadID string) (SessionContext, *Mailbox) {
	m := NewMailbox()
	return SessionContext{SessionID: "session-" + threadID, WorktreeID: "worktree-1", Events: m}, m
}

func TestRecoverableDisconnectFailsPendingWithoutStoppingActiveSession(t *testing.T) {
	pending, sessions, dead := newPendingRequests(), newActiveSessions(), &atomic.Bool{}
	ctx, events := session("thread-1")
	sessions.put("thread-1", ctx)
	ch := pending.add(1)

	if !markConnectionDead(pending, dead) {
		t.Fatal("first markConnectionDead must report the transition")
	}
	if r := <-ch; r.err == nil {
		t.Fatal("pending request must fail")
	}
	if _, err := events.RecvTimeout(0); !errors.Is(err, ErrTimeout) {
		t.Fatalf("session got an event: %v", err)
	}
}

func TestReconnectSnapshotIsDeliveredToTheActiveRun(t *testing.T) {
	sessions := newActiveSessions()
	ctx, events := session("thread-1")
	sessions.put("thread-1", ctx)
	snapshot, _ := jv.DecodeString(`{"thread":{"turns":[{"id":"turn-1","status":"completed"}]}}`)

	notifyThreadReconnected(sessions, "thread-1", snapshot)

	ev, err := events.RecvTimeout(0)
	if err != nil || ev.Kind != Reconnected || jv.Marshal(ev.Snapshot) != jv.Marshal(snapshot) {
		t.Fatalf("got %+v, %v; want the reconnect snapshot", ev, err)
	}
}

func TestFailedConcurrentRecoveryStopsThePreservedRun(t *testing.T) {
	sessions := newActiveSessions()
	ctx, events := session("thread-1")
	sessions.put("thread-1", ctx)

	finishSessionRecovery(errors.New("initialize failed"), sessions)

	if ev, err := events.RecvTimeout(0); err != nil || ev.Kind != ServerDied {
		t.Fatalf("got %+v, %v; want ServerDied", ev, err)
	}
}

func TestInitializeTimeoutClearsOnlyThePendingInitializeID(t *testing.T) {
	pending := newPendingRequests()
	pending.add(1)
	other := pending.add(2)
	pending.take(1)
	if pending.len() != 1 {
		t.Fatalf("pending = %d, want 1", pending.len())
	}
	select {
	case r := <-other:
		t.Fatalf("other request answered: %+v", r)
	default:
	}
}

func TestServerPidRecordRoundTripAndLegacyForms(t *testing.T) {
	socket := "/tmp/jean-codex.sock"
	data := jv.Marshal(serverPidRecord{JeanPID: 1, ServerPID: 2, SocketPath: &socket})
	if data != `{"jean_pid":1,"server_pid":2,"socket_path":"/tmp/jean-codex.sock"}` {
		t.Fatalf("pid file = %s", data)
	}
	parsed, ok := parsePidRecord([]byte(data))
	if !ok || parsed.JeanPID != 1 || parsed.ServerPID != 2 || parsed.SocketPath == nil || *parsed.SocketPath != socket {
		t.Fatalf("parsed = %+v, %v", parsed, ok)
	}
	legacy, ok := parsePidRecord([]byte(`{"jean_pid":10,"server_pid":20}`))
	if !ok || legacy.JeanPID != 10 || legacy.ServerPID != 20 || legacy.ProxyPID != nil || legacy.SocketPath != nil {
		t.Fatalf("legacy = %+v, %v", legacy, ok)
	}
	if _, ok := parsePidRecord([]byte(`{"jean_pid":1}`)); ok {
		t.Fatal("a record without server_pid must not parse")
	}
}

func TestManagedCodexHomePidRecordsAreDetectedAndNotRewritten(t *testing.T) {
	if pidJSONUsesManagedCodexHome(`{"jean_pid":1,"server_pid":2}`) ||
		pidJSONUsesManagedCodexHome(`{"jean_pid":1,"server_pid":2,"codex_home":null}`) ||
		pidJSONUsesManagedCodexHome(`{"jean_pid":1,"server_pid":2,"codex_home":"  "}`) {
		t.Fatal("no managed home recorded")
	}
	if !pidJSONUsesManagedCodexHome(`{"jean_pid":1,"server_pid":2,"codex_home":"/tmp/jean/provider-accounts/codex/work"}`) {
		t.Fatal("managed home not detected")
	}
	legacy := `{"jean_pid":1,"server_pid":2,"proxy_pid":null,"socket_path":"/tmp/jean-codex.sock","codex_home":"/tmp/jean/provider-accounts/codex/work"}`
	parsed, ok := parsePidRecord([]byte(legacy))
	if !ok {
		t.Fatal("legacy record must parse")
	}
	rewritten := jv.Marshal(parsed)
	if pidJSONUsesManagedCodexHome(rewritten) || !strings.Contains(rewritten, `"server_pid":2`) {
		t.Fatalf("rewritten = %s", rewritten)
	}
}

func TestHandleServerLineRoutesMessages(t *testing.T) {
	pending, sessions := newPendingRequests(), newActiveSessions()
	ctx1, events1 := session("thread-1")
	ctx2, events2 := session("thread-2")
	sessions.put("thread-1", ctx1)
	sessions.put("thread-2", ctx2)

	ok := pending.add(7)
	failed := pending.add(8)
	handleServerLine(`{"jsonrpc":"2.0","id":7,"result":{"thread":{"id":"t"}}}`, pending, sessions)
	handleServerLine(`{"jsonrpc":"2.0","id":8,"error":{"code":-1}}`, pending, sessions)
	if r := <-ok; r.err != nil || jv.Marshal(r.result) != `{"thread":{"id":"t"}}` {
		t.Fatalf("response = %+v", r)
	}
	if r := <-failed; r.err == nil || r.err.Error() != "Unknown error" {
		t.Fatalf("error response = %+v", r)
	}

	handleServerLine(`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"threadId":"thread-1","delta":"hi"}}`, pending, sessions)
	handleServerLine(`{"jsonrpc":"2.0","method":"thread/started","params":{"thread":{"id":"thread-2"}}}`, pending, sessions)
	handleServerLine(`{"jsonrpc":"2.0","method":"account/rateLimits/updated","params":{}}`, pending, sessions)
	handleServerLine(`{"jsonrpc":"2.0","id":3,"method":"item/commandExecution/requestApproval","params":{"threadId":"thread-1"}}`, pending, sessions)
	handleServerLine(`{"jsonrpc":"2.0","id":4,"method":"item/commandExecution/requestApproval","params":{}}`, pending, sessions)
	handleServerLine(`not json`, pending, sessions)

	want1 := []string{"N:item/agentMessage/delta", "N:account/rateLimits/updated", "R3:item/commandExecution/requestApproval"}
	want2 := []string{"N:thread/started", "N:account/rateLimits/updated"}
	for _, c := range []struct {
		m    *Mailbox
		want []string
	}{{events1, want1}, {events2, want2}} {
		var got []string
		for {
			ev, err := c.m.RecvTimeout(0)
			if err != nil {
				break
			}
			if ev.Kind == ServerRequest {
				got = append(got, "R"+jv.Marshal(ev.ID)+":"+ev.Method)
			} else {
				got = append(got, "N:"+ev.Method)
			}
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("routed %v, want %v", got, c.want)
		}
	}
}

func TestFailConnectionNotifiesSessionsAndFailsPendingOnce(t *testing.T) {
	pending, sessions, dead := newPendingRequests(), newActiveSessions(), &atomic.Bool{}
	ctx, events := session("thread-1")
	sessions.put("thread-1", ctx)
	ch := pending.add(1)

	failConnection(pending, sessions, dead)
	if !dead.Load() {
		t.Fatal("connection not marked dead")
	}
	if ev, err := events.RecvTimeout(0); err != nil || ev.Kind != ServerDied {
		t.Fatalf("got %+v, %v; want ServerDied", ev, err)
	}
	if r := <-ch; r.err == nil || r.err.Error() != "Server died" {
		t.Fatalf("pending = %+v", r)
	}
	failConnection(pending, sessions, dead)
	if _, err := events.RecvTimeout(0); !errors.Is(err, ErrTimeout) {
		t.Fatal("second failConnection must not notify again")
	}
}

// --- With a fake app-server -------------------------------------------------

func resetServerState() {
	ShutdownServer()
	usageCount.Store(0)
	appRuntime.Store(nil)
	idleTimeoutMs.Store(600_000)
	socketReconnectInProgress.Store(false)
}

// fakeRuntime is a temp data dir whose managed Codex binary is the test
// binary in fake app-server mode.
func fakeRuntime(t *testing.T, stdio bool) *core.Runtime {
	t.Helper()
	resetServerState()
	t.Cleanup(resetServerState)
	// Short base path: the socket must fit in sun_path.
	dir, err := os.MkdirTemp("", "jcx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	rt, err := core.NewRuntime(filepath.Join(dir, "d"), dir)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(clicodex.BinaryPath(rt)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, clicodex.BinaryPath(rt)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JEAN_FAKE_CODEX_APP_SERVER", "1")
	if stdio {
		t.Setenv("JEAN_CODEX_STDIO", "1")
	} else {
		t.Setenv("JEAN_CODEX_STDIO", "")
	}
	return rt
}

func serverRunning() bool {
	mu.Lock()
	defer mu.Unlock()
	return current != nil
}

func currentPID(t *testing.T) int {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	if current == nil {
		t.Fatal("no server")
	}
	return current.serverPID
}

func exerciseServer(t *testing.T, rt *core.Runtime) {
	t.Helper()
	if err := EnsureRunning(rt); err != nil {
		t.Fatalf("EnsureRunning: %v", err)
	}
	if !IsServerAlive() {
		t.Fatal("server not alive after EnsureRunning")
	}
	result, err := SendRequest("thread/goal/get", map[string]any{"threadId": "thread-1"})
	if err != nil || jv.Marshal(result) != `{"goal":null}` {
		t.Fatalf("goal/get = %s, %v", jv.Marshal(result), err)
	}
	if _, err := SendRequest("thread/goal/clear", nil); err == nil || err.Error() != "boom" {
		t.Fatalf("goal/clear error = %v, want boom", err)
	}

	ctx, events := session("thread-1")
	RegisterSession("thread-1", ctx)
	if _, err := SendRequest("test/notify", map[string]any{
		"notification": map[string]any{"jsonrpc": "2.0", "method": "turn/started", "params": map[string]any{"threadId": "thread-1", "turn": map[string]any{"id": "turn-1"}}},
	}); err != nil {
		t.Fatal(err)
	}
	ev, err := events.RecvTimeout(5 * time.Second)
	if err != nil || ev.Kind != Notification || ev.Method != "turn/started" || jv.StrOr(jv.Get(ev.Params, "turn"), "id", "") != "turn-1" {
		t.Fatalf("notification = %+v, %v", ev, err)
	}
	UnregisterSession("thread-1")
	if _, err := events.Recv(); !errors.Is(err, ErrClosed) {
		t.Fatalf("mailbox after unregister: %v, want ErrClosed", err)
	}
	if n := usageCount.Load(); n != 0 {
		t.Fatalf("usage count = %d, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(rt.DataDir, "codex-app-server.pid")); err != nil {
		t.Fatalf("pid file missing: %v", err)
	}
}

func TestStdioTransportEndToEnd(t *testing.T) {
	rt := fakeRuntime(t, true)
	exerciseServer(t, rt)
	ShutdownServer()
	if serverRunning() || IsServerAlive() {
		t.Fatal("server still running after shutdown")
	}
	if _, err := SendRequest("x", nil); err == nil || err.Error() != "Codex app-server not running" {
		t.Fatalf("SendRequest after shutdown = %v", err)
	}
}

func TestMissingCLIFailsAndRollsBackUsage(t *testing.T) {
	rt := fakeRuntime(t, true)
	os.Remove(clicodex.BinaryPath(rt))
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	err := EnsureRunning(rt)
	if err == nil || !strings.Contains(err.Error(), "Please install it in Settings > General.") {
		t.Fatalf("EnsureRunning = %v", err)
	}
	if n := usageCount.Load(); n != 0 {
		t.Fatalf("usage count = %d after failed start", n)
	}
}

func TestIdleTimerIsSupersededByLaterUsage(t *testing.T) {
	rt := fakeRuntime(t, true)
	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	ReleaseUsage()
	idleTimeoutMs.Store(1_000)
	ms := func(n int) time.Duration { return time.Duration(n) * time.Millisecond }

	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	ReleaseUsage() // timer A due at ~1000ms
	time.Sleep(ms(600))
	if err := EnsureRunning(rt); err != nil {
		t.Fatal(err)
	}
	ReleaseUsage() // timer B due at ~1600ms
	time.Sleep(ms(700))
	if !serverRunning() {
		t.Fatal("stale timer must not stop the server")
	}
	time.Sleep(ms(1_000))
	if serverRunning() {
		t.Fatal("latest timer stops the idle server")
	}
	if n := usageCount.Load(); n != 0 {
		t.Fatalf("usage count = %d", n)
	}
}
