package opencodeserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func TestAcquireStartsOneSharedV1ServerWithJeanArgsExtraArgsAndConfig(t *testing.T) {
	f := newFixture(t, "1.19.5")
	// --port is a flag Jean passes itself, so it is dropped.
	f.writePreferences(`{"opencode_auto_compact": false, "cli_extra_args": {"opencode": "--pure --port 9"}}`)
	t.Setenv(configContentEnv, `{"model":"x/y","compaction":{"buffer":"15%"}}`)

	first, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}

	want := Server{URL: "http://127.0.0.1:" + strconv.Itoa(f.m.port), API: APIV1}
	if first != want || second != want {
		t.Fatalf("acquire = %v, %v; want %v twice", first, second, want)
	}
	serves := f.serves()
	if len(serves) != 1 {
		t.Fatalf("spawned %d servers, want 1 shared", len(serves))
	}
	wantArgs := []string{"serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(f.m.port), "--pure"}
	if !slices.Equal(serves[0].Args, wantArgs) {
		t.Fatalf("serve args = %q, want %q", serves[0].Args, wantArgs)
	}
	var config map[string]any
	if serves[0].Config == nil || json.Unmarshal([]byte(*serves[0].Config), &config) != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT = %v", serves[0].Config)
	}
	compaction := config["compaction"].(map[string]any)
	if config["model"] != "x/y" || compaction["buffer"] != "15%" || compaction["auto"] != false {
		t.Fatalf("merged config = %v", config)
	}
	if serves[0].Password != "" {
		t.Fatal("a 1.x server must not get a password")
	}
	record, ok := f.pidFile()
	if !ok || record.ServerPID != serves[0].PID || record.JeanPID != os.Getpid() || record.Port != f.m.port || record.Password != nil {
		t.Fatalf("pid file = %+v, %v", record, ok)
	}
}

func TestServeGetsNoConfigContentWhenAutoCompactIsUnset(t *testing.T) {
	f := newFixture(t, "1.19.5")
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	if c := f.serves()[0].Config; c != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT = %q, want unset", *c)
	}
}

func TestExtraArgsErrorFailsTheAcquire(t *testing.T) {
	f := newFixture(t, "1.19.5")
	f.writePreferences(`{"cli_extra_args": {"opencode": "--pure '"}}`)
	if _, err := f.m.acquire(f.rt); err == nil || !strings.Contains(err.Error(), "Invalid quoting") {
		t.Fatalf("err = %v, want an invalid quoting error", err)
	}
	if len(f.serves()) != 0 {
		t.Fatal("no server may start when extra args fail")
	}
}

func TestV2ServerGetsAPasswordBasicAuthAndALogFile(t *testing.T) {
	f := newFixture(t, "opencode v2.3.0")
	server, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	if server.API != APIV2 || len(server.Password) != 32 {
		t.Fatalf("server = %v (password length %d)", server, len(server.Password))
	}
	if strings.Contains(server.String(), server.Password) {
		t.Fatal("String() leaks the password")
	}
	if got := f.serves()[0].Password; got != server.Password {
		t.Fatalf("%s = %q, want the server password", serverPasswordEnv, got)
	}

	status := func(authorize bool) int {
		req, _ := http.NewRequest(http.MethodGet, server.URL+"/api/info", nil)
		if authorize {
			server.Authorize(req)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := status(true); got != http.StatusOK {
		t.Fatalf("authorized /api/info = %d", got)
	}
	if got := status(false); got != http.StatusUnauthorized {
		t.Fatalf("anonymous /api/info = %d", got)
	}

	path := filepath.Join(f.rt.DataDir, pidFileName)
	record, ok := readPIDFile(path)
	if !ok || record.Password == nil || *record.Password != server.Password {
		t.Fatalf("pid file = %+v", record)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("pid file mode = %v, %v", info.Mode(), err)
	}
	logData, err := os.ReadFile(filepath.Join(f.rt.DataDir, serverLogFile))
	if err != nil || !strings.Contains(string(logData), "opencode server listening") {
		t.Fatalf("server log = %q, %v", logData, err)
	}
}

func TestReleaseStopsTheServerAfterTheIdleGraceOnlyWhenUnused(t *testing.T) {
	f := newFixture(t, "1.19.5")
	f.m.idleTimeout = 150 * time.Millisecond
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID

	f.m.release(f.rt)
	time.Sleep(400 * time.Millisecond)
	if _, ok := f.m.current(); !ok {
		t.Fatal("server stopped while a reference was still held")
	}

	f.m.release(f.rt)
	if _, ok := f.m.current(); !ok {
		t.Fatal("server must survive the idle grace period")
	}
	eventually(t, "idle stop", func() bool { return !platform.IsProcessAlive(pid) })
	if _, ok := f.m.current(); ok {
		t.Fatal("current() reports a stopped server")
	}
	if _, ok := f.pidFile(); ok {
		t.Fatal("pid file survives the stop")
	}
}

func TestReleaseStopsAtOnceWhenKeepWarmIsOff(t *testing.T) {
	f := newFixture(t, "1.19.5")
	f.writePreferences(`{"keep_ai_servers_warm": false}`)
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID
	f.m.release(f.rt)
	if platform.IsProcessAlive(pid) {
		t.Fatal("server still running after the last release with keep_ai_servers_warm off")
	}
}

func TestLaterUsageSupersedesAnEarlierIdleTimer(t *testing.T) {
	f := newFixture(t, "1.19.5")
	f.m.idleTimeout = 600 * time.Millisecond
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID
	f.m.release(f.rt) // timer A due at ~600ms
	time.Sleep(350 * time.Millisecond)
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	f.m.release(f.rt) // timer B due at ~950ms

	time.Sleep(400 * time.Millisecond) // ~750ms: past timer A only
	if !platform.IsProcessAlive(pid) {
		t.Fatal("stale timer stopped the server")
	}
	eventually(t, "latest timer stops the idle server", func() bool { return !platform.IsProcessAlive(pid) })
}

func TestIdleStopStandsDownWhenAcquiredBeforeTheCheck(t *testing.T) {
	f := newFixture(t, "1.19.5")
	epoch := f.m.epoch.Load()
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	if f.m.stopIfIdle(epoch) {
		t.Fatal("in-use server must not be stopped")
	}
	f.m.usage.Add(-1)
	if f.m.stopIfIdle(epoch) {
		t.Fatal("usage after the timer was armed supersedes it")
	}
	if !f.m.stopIfIdle(f.m.epoch.Load()) {
		t.Fatal("idle server with a current epoch must stop")
	}
}

func TestAcquireRestartsACrashedServer(t *testing.T) {
	f := newFixture(t, "1.19.5")
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	first := f.serves()[0].PID
	if err := platform.KillProcess(first); err != nil {
		t.Fatal(err)
	}
	eventually(t, "crash", func() bool { return !f.m.proc.alive() })

	server, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	serves := f.serves()
	if len(serves) != 2 || serves[1].PID == first {
		t.Fatalf("serves = %+v, want a second server", serves)
	}
	if probeHealth(server.URL, "") != healthyV1 {
		t.Fatal("restarted server is not healthy")
	}
	if record, _ := f.pidFile(); record.ServerPID != serves[1].PID {
		t.Fatalf("pid file points at %d, want %d", record.ServerPID, serves[1].PID)
	}
}

func TestStartupFailureReportsSanitizedDiagnostics(t *testing.T) {
	f := newFixture(t, "1.19.5")
	t.Setenv(envCrash, "provider failed: token=abcdef0123456789")
	f.m.startAttempts = 3
	_, err := f.m.acquire(f.rt)
	if err == nil {
		t.Fatal("acquire succeeded against a crashing server")
	}
	msg := err.Error()
	for _, want := range []string{
		"OpenCode server started but did not become healthy in time. Diagnostics: ",
		"[log] provider failed: [redacted]",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "abcdef") {
		t.Fatalf("error leaks the token: %q", msg)
	}
}

func TestV2StartupFailureReadsDiagnosticsFromTheLogFile(t *testing.T) {
	f := newFixture(t, "opencode v2.3.0")
	t.Setenv(envCrash, "cannot bind port")
	f.m.startAttempts = 3
	_, err := f.m.acquire(f.rt)
	if err == nil || !strings.Contains(err.Error(), "[log] cannot bind port") {
		t.Fatalf("err = %v", err)
	}
}

func TestMissingCLIErrors(t *testing.T) {
	f := newFixture(t, "1.19.5")
	missing := filepath.Join(t.TempDir(), "opencode")
	f.m.resolveBinary = func(*core.Runtime) string { return missing }
	_, err := f.m.acquire(f.rt)
	want := "OpenCode CLI not found at " + missing + ". Install it in Settings > General."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestCLINewerThan2xIsUnsupported(t *testing.T) {
	f := newFixture(t, "opencode v3.0.0")
	_, err := f.m.acquire(f.rt)
	if err == nil || !strings.Contains(err.Error(), "does not serve a supported OpenCode API (1.x or 2.x)") {
		t.Fatalf("err = %v", err)
	}
	if len(f.serves()) != 0 {
		t.Fatal("no server may start for an unsupported CLI")
	}
}

// listenOn serves h on the manager's port, like a server Jean did not start.
func listenOn(t *testing.T, port int, h http.Handler) {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
}

func TestUsesAnUnmanagedServerAlreadyOnThePort(t *testing.T) {
	f := newFixture(t, "1.19.5")
	listenOn(t, f.m.port, fakeHandler(false, ""))

	server, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	if server.API != APIV1 || server.URL != f.m.url() {
		t.Fatalf("server = %v", server)
	}
	if len(f.serves()) != 0 {
		t.Fatal("spawned a server although one was running")
	}
	if s := f.m.status(); !s.Running || s.Managed {
		t.Fatalf("status = %+v, want running unmanaged", s)
	}
}

func TestUnmanagedV2ServerNeedsItsPassword(t *testing.T) {
	f := newFixture(t, "1.19.5")
	listenOn(t, f.m.port, fakeHandler(true, "hunter2"))

	_, err := f.m.acquire(f.rt)
	want := "The OpenCode 2.x server at " + f.m.url() + " requires a password. Stop it so Jean can start " +
		"its own server, or start Jean with OPENCODE_SERVER_PASSWORD set to that server's password."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}

	t.Setenv(serverPasswordEnv, "hunter2")
	server, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	if server.API != APIV2 || server.Password != "hunter2" {
		t.Fatalf("server = %v", server)
	}
}

func TestUnmanagedServerWithAnUnknownAPIIsUnsupported(t *testing.T) {
	f := newFixture(t, "1.19.5")
	listenOn(t, f.m.port, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!doctype html>"))
	}))
	_, err := f.m.acquire(f.rt)
	if err == nil || !strings.Contains(err.Error(), "does not serve a supported OpenCode API") {
		t.Fatalf("err = %v", err)
	}
}

func TestShutdownKeepsAV2ServerWithUnfinishedTurnsForTheNextJean(t *testing.T) {
	f := newFixture(t, "opencode v2.3.0")
	server, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID
	err = store.WithMetadataMut(f.rt, "session-1", "worktree-1", "Session 1", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{
			RunID:        "run-1",
			Status:       model.RunRunning,
			OpencodeTurn: &model.OpenCodeTurnRef{SessionID: "ses_1", PromptID: "prm_1"},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if f.m.shutdown(f.rt) {
		t.Fatal("shutdown stopped a server with unfinished turns")
	}
	if !platform.IsProcessAlive(pid) {
		t.Fatal("server died on shutdown")
	}

	next := f.newManager(f.m.port, "")
	next.cleanupOrphaned(f.rt) // keeps it: unfinished turns
	// The user clears the turn before the first acquire: the recorded
	// password must still give access to the kept server.
	err = store.WithMetadataMut(f.rt, "session-1", "worktree-1", "Session 1", 0, func(m *model.SessionMetadata) error {
		m.Runs = nil
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	adopted, err := next.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	if adopted != server || len(f.serves()) != 1 {
		t.Fatalf("adopted %v (serves %d), want %v without a new spawn", adopted, len(f.serves()), server)
	}
	if !next.stop() {
		t.Fatal("stop did not stop the adopted server")
	}
	eventually(t, "adopted server stops", func() bool { return probeHealth(server.URL, server.Password) == unreachable })
}

// A 1.x server keeps running for an unfinished turn too, and the next Jean
// (a new process) adopts it (#1021). Its output goes to a file: a pipe would
// break when Jean exits.
func TestShutdownKeepsAV1ServerWithUnfinishedTurnsForTheNextJean(t *testing.T) {
	f := newFixture(t, "1.19.5")
	server, err := f.m.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID
	err = store.WithMetadataMut(f.rt, "session-1", "worktree-1", "Session 1", 0, func(m *model.SessionMetadata) error {
		m.Runs = append(m.Runs, model.RunEntry{
			RunID:        "run-1",
			Status:       model.RunRunning,
			OpencodeTurn: &model.OpenCodeTurnRef{SessionID: "ses_1", API: "1", StartedAtMs: 1},
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.m.shutdown(f.rt) || !platform.IsProcessAlive(pid) {
		t.Fatal("shutdown stopped a 1.x server with unfinished turns")
	}

	// A Jean that still runs owns its 1.x server: no adoption.
	if p := f.newManager(f.m.port, "").adopt(f.rt); p != nil {
		t.Fatal("adopted the 1.x server of a running Jean")
	}

	// The next Jean runs as another process.
	pidPath := filepath.Join(f.rt.DataDir, pidFileName)
	writePIDFileAs(t, pidPath, pidRecord{JeanPID: exitedPID(t), ServerPID: pid, Port: f.m.port})
	next := f.newManager(f.m.port, "")
	next.cleanupOrphaned(f.rt) // keeps it: unfinished turns
	adopted, err := next.acquire(f.rt)
	if err != nil {
		t.Fatal(err)
	}
	if adopted != server || len(f.serves()) != 1 {
		t.Fatalf("adopted %v (serves %d), want %v without a new spawn", adopted, len(f.serves()), server)
	}
	if !next.stop() {
		t.Fatal("stop did not stop the adopted server")
	}
	eventually(t, "adopted server stops", func() bool { return probeHealth(server.URL, "") == unreachable })
}

func TestShutdownStopsAV2ServerWithoutUnfinishedTurns(t *testing.T) {
	f := newFixture(t, "opencode v2.3.0")
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID
	if !f.m.shutdown(f.rt) || platform.IsProcessAlive(pid) {
		t.Fatal("shutdown left the server running")
	}
}

func TestCleanupKillsTheServerOfACrashedJeanOnly(t *testing.T) {
	f := newFixture(t, "1.19.5")
	if _, err := f.m.acquire(f.rt); err != nil {
		t.Fatal(err)
	}
	pid := f.serves()[0].PID
	pidPath := filepath.Join(f.rt.DataDir, pidFileName)

	// The owning Jean (this process) is alive: leave the server alone.
	f.newManager(f.m.port, "").cleanupOrphaned(f.rt)
	if !platform.IsProcessAlive(pid) {
		t.Fatal("cleanup killed a server whose Jean is alive")
	}

	// Pretend the owning Jean crashed.
	dead := exitedPID(t)
	writePIDFileAs(t, pidPath, pidRecord{JeanPID: dead, ServerPID: pid, Port: f.m.port})
	f.newManager(f.m.port, "").cleanupOrphaned(f.rt)
	eventually(t, "orphan dies", func() bool { return !f.m.proc.alive() })
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("pid file survives cleanup: %v", err)
	}
}

func TestCleanupRemovesAStaleOrCorruptPIDFile(t *testing.T) {
	f := newFixture(t, "1.19.5")
	pidPath := filepath.Join(f.rt.DataDir, pidFileName)
	writePIDFileAs(t, pidPath, pidRecord{JeanPID: exitedPID(t), ServerPID: exitedPID(t), Port: f.m.port})
	f.m.cleanupOrphaned(f.rt)
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatal("stale pid file survives cleanup")
	}
	if err := os.WriteFile(pidPath, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.m.cleanupOrphaned(f.rt)
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatal("corrupt pid file survives cleanup")
	}
}

func exitedPID(t *testing.T) int {
	t.Helper()
	cmd := platform.SilentCommand("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func writePIDFileAs(t *testing.T, path string, record pidRecord) {
	t.Helper()
	data, _ := json.Marshal(record)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCommandsStartReportAndStopTheServer(t *testing.T) {
	f := newFixture(t, "1.19.5")
	saved := servers
	servers = f.m
	t.Cleanup(func() { servers = saved })
	ctx := context.Background()
	call := func(name string) string {
		t.Helper()
		out, err := core.Dispatch(ctx, f.rt, name, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return string(out)
	}
	stopped := `{"running":false,"url":null,"port":null,"hostname":null,"managed":false}`
	port := strconv.Itoa(f.m.port)
	running := `{"running":true,"url":"http://127.0.0.1:` + port + `","port":` + port + `,"hostname":"127.0.0.1","managed":true}`

	if got := call("get_opencode_server_status"); got != stopped {
		t.Fatalf("status before start = %s", got)
	}
	if got := call("start_opencode_server"); got != running {
		t.Fatalf("start = %s", got)
	}
	if got := call("get_opencode_server_status"); got != running {
		t.Fatalf("status after start = %s", got)
	}
	if got := call("stop_opencode_server"); got != "null" {
		t.Fatalf("stop = %s", got)
	}
	if got := call("get_opencode_server_status"); got != stopped {
		t.Fatalf("status after stop = %s", got)
	}
}
