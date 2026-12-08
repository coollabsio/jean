//go:build unix

package sshtunnel

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const testToken = "token-value-1234"

type harness struct {
	supervisor *Supervisor
	dir        string
	log        string
	mu         sync.Mutex
	events     []TunnelStatus
}

func fastTiming() timing {
	return timing{
		portWait:             80 * time.Millisecond,
		healthAttempts:       1,
		healthInterval:       time.Millisecond,
		maxRetryableAttempts: 3,
		backoffMs:            func(uint32) uint64 { return 0 },
		previewWait:          3 * time.Second,
	}
}

// newHarness builds a supervisor whose ssh is this test binary in fake mode.
func newHarness(t *testing.T, mode string, tm timing) *harness {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{dir: dir, log: filepath.Join(dir, "ssh.log")}
	script := filepath.Join(dir, "fake-ssh")
	body := "#!/bin/sh\nJEAN_FAKE_SSH=" + mode +
		" JEAN_FAKE_SSH_LOG=" + platform.ShellEscape(h.log) +
		" JEAN_FAKE_SSH_TOKEN=" + testToken +
		" exec " + platform.ShellEscape(exe) + " \"$@\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	h.supervisor = newSupervisor(filepath.Join(dir, "state"), script, &secretStore{dir: filepath.Join(dir, "secrets")},
		func(status TunnelStatus) {
			h.mu.Lock()
			h.events = append(h.events, status)
			h.mu.Unlock()
		}, tm)
	t.Cleanup(h.supervisor.Shutdown)
	if err := h.supervisor.Trust(TrustHostKeyInput{
		Host: "build.example", CanonicalHost: "build.example", Port: 22,
		KeyType: "ssh-ed25519", PublicKey: sampleKey, Fingerprint: sampleFingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.supervisor.StoreSecret(testProfile, testToken); err != nil {
		t.Fatal(err)
	}
	return h
}

func testSpec(localPort uint16) TunnelSpec {
	return TunnelSpec{
		ProfileID:          testProfile,
		User:               "ubuntu",
		Host:               "build.example",
		SSHPort:            22,
		RemoteHost:         "127.0.0.1",
		RemotePort:         3456,
		LocalPort:          localPort,
		HostKeyFingerprint: sampleFingerprint,
	}
}

func (h *harness) states() []TunnelState {
	h.mu.Lock()
	defer h.mu.Unlock()
	states := make([]TunnelState, len(h.events))
	for i, e := range h.events {
		states[i] = e.Status
	}
	return states
}

func (h *harness) waitFor(pred func([]TunnelState) bool) []TunnelState {
	deadline := time.Now().Add(5 * time.Second)
	for {
		states := h.states()
		if pred(states) || time.Now().After(deadline) {
			return states
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func has(states []TunnelState, want TunnelState) bool {
	for _, s := range states {
		if s == want {
			return true
		}
	}
	return false
}

func TestDroppedTunnelReconnectsWithBoundedBackoffThenStops(t *testing.T) {
	h := newHarness(t, "refused", fastTiming())
	if err := h.supervisor.Start(testSpec(0)); err != nil {
		t.Fatal(err)
	}
	states := h.waitFor(func(s []TunnelState) bool { return has(s, stateFailed) })
	if !has(states, stateReconnecting) || !has(states, stateFailed) {
		t.Fatalf("states = %v", states)
	}
	status, _ := h.supervisor.status(testProfile)
	if status.Status != stateFailed || status.Attempt != 3 || status.Error == nil || !strings.Contains(*status.Error, "Reconnecting") {
		t.Fatalf("status = %+v", status)
	}
}

func TestChangedHostKeyStopsWithoutRetryLoop(t *testing.T) {
	h := newHarness(t, "hostkey", fastTiming())
	if err := h.supervisor.Start(testSpec(0)); err != nil {
		t.Fatal(err)
	}
	states := h.waitFor(func(s []TunnelState) bool { return has(s, stateFailed) })
	if has(states, stateReconnecting) {
		t.Fatalf("host key failure retried: %v", states)
	}
	status, _ := h.supervisor.status(testProfile)
	if status.Error == nil || !strings.Contains(*status.Error, "host key") {
		t.Fatalf("status = %+v", status)
	}
}

func TestStopReapsARunningTunnel(t *testing.T) {
	tm := fastTiming()
	tm.portWait = 10 * time.Second
	h := newHarness(t, "sleep", tm)
	if err := h.supervisor.Start(testSpec(0)); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(s []TunnelState) bool { return len(s) > 0 })
	started := time.Now()
	h.supervisor.Stop(testProfile)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("stop took %v", elapsed)
	}
	status, _ := h.supervisor.status(testProfile)
	if status.Status != stateStopped {
		t.Fatalf("status = %+v", status)
	}
}

func TestRestartReusesTheSameSpecWithoutASecondSupervisor(t *testing.T) {
	tm := fastTiming()
	tm.portWait = 10 * time.Second
	h := newHarness(t, "sleep", tm)
	if err := h.supervisor.Start(testSpec(0)); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(s []TunnelState) bool { return len(s) > 0 })
	status, _ := h.supervisor.status(testProfile)
	for _, port := range []uint16{*status.LocalPort, 0} {
		if err := h.supervisor.Start(testSpec(port)); err != nil {
			t.Fatal(err)
		}
	}
	h.supervisor.mu.Lock()
	n := len(h.supervisor.tunnels)
	h.supervisor.mu.Unlock()
	if n != 1 || len(h.states()) != 1 {
		t.Fatalf("tunnels=%d states=%v", n, h.states())
	}
}

func TestRestartWithANewSpecHidesTheOldSupervisorsStatus(t *testing.T) {
	tm := fastTiming()
	tm.portWait = 10 * time.Second
	h := newHarness(t, "sleep", tm)
	if err := h.supervisor.Start(testSpec(0)); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(s []TunnelState) bool { return len(s) > 0 })
	changed := testSpec(0)
	changed.RemotePort = 4000
	// Start returns after the old supervisor exited, so its last publish is done.
	if err := h.supervisor.Start(changed); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(s []TunnelState) bool { return len(s) > 1 })
	if states := h.states(); has(states, stateStopped) {
		t.Fatalf("the replaced supervisor published: %v", states)
	}
	if status, _ := h.supervisor.status(testProfile); status.Status != stateConnecting {
		t.Fatalf("status = %+v", status)
	}
}

func TestUnavailablePreferredPortAllocatesAnother(t *testing.T) {
	h := newHarness(t, "refused", fastTiming())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	occupied := uint16(listener.Addr().(*net.TCPAddr).Port)
	if err := h.supervisor.Start(testSpec(occupied)); err != nil {
		t.Fatal(err)
	}
	h.waitFor(func(s []TunnelState) bool { return len(s) > 0 })
	status, _ := h.supervisor.status(testProfile)
	if status.LocalPort == nil || *status.LocalPort == occupied {
		t.Fatalf("status = %+v", status)
	}
}

func TestUntrustedHostKeyRefusesToStart(t *testing.T) {
	h := newHarness(t, "sleep", fastTiming())
	spec := testSpec(0)
	spec.HostKeyFingerprint = "SHA256:missing"
	if err := h.supervisor.Start(spec); err == nil || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("err = %v", err)
	}
	if len(h.states()) != 0 {
		t.Fatalf("events = %v", h.states())
	}
}

func TestTunnelBecomesReadyThenStopReleasesPreviews(t *testing.T) {
	tm := fastTiming()
	tm.portWait = 10 * time.Second
	tm.healthAttempts = 20
	tm.healthInterval = 50 * time.Millisecond
	h := newHarness(t, "jean", tm)
	status, err := h.supervisor.StartAndWaitReady(testSpec(0), 10*time.Second)
	if err != nil {
		t.Fatalf("not ready: %v (states %v)", err, h.states())
	}
	if status.LocalURL == nil || *status.LocalURL != "http://127.0.0.1:"+strconv.Itoa(int(*status.LocalPort)) {
		t.Fatalf("status = %+v", status)
	}
	port, err := forwardOnFreePort(h.supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(int(port)), time.Second); err != nil {
		t.Fatalf("preview not listening: %v", err)
	}
	h.supervisor.Stop(testProfile)
	if got, _ := h.supervisor.status(testProfile); got.Status != stateStopped {
		t.Fatalf("status = %+v", got)
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(int(port)), 200*time.Millisecond); err == nil {
		t.Fatal("preview forward survived stop")
	}
	if log, _ := os.ReadFile(h.log); strings.Contains(string(log), testToken) {
		t.Fatal("token reached ssh arguments")
	}
}

func TestRejectedTokenFailsWithoutRetry(t *testing.T) {
	tm := fastTiming()
	tm.portWait = 10 * time.Second
	h := newHarness(t, "jean", tm)
	if err := h.supervisor.StoreSecret(testProfile, "wrong-token-999"); err != nil {
		t.Fatal(err)
	}
	_, err := h.supervisor.StartAndWaitReady(testSpec(0), 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "SSH key authentication failed") || strings.Contains(err.Error(), "wrong-token-999") {
		t.Fatalf("err = %v", err)
	}
	if has(h.states(), stateReconnecting) {
		t.Fatalf("auth failure retried: %v", h.states())
	}
}

func TestAuthTestReportsTheRemoteSystem(t *testing.T) {
	h := newHarness(t, "exec", fastTiming())
	got, err := h.supervisor.TestAuth("ubuntu", "build.example", 22, nil, sampleFingerprint)
	if err != nil || got != "Linux x86_64" {
		t.Fatalf("TestAuth = %q, %v", got, err)
	}
	h2 := newHarness(t, "auth", fastTiming())
	if _, err := h2.supervisor.TestAuth("ubuntu", "build.example", 22, nil, sampleFingerprint); err == nil || !strings.Contains(err.Error(), "Password login is not supported") {
		t.Fatalf("auth failure err = %v", err)
	}
	if _, err := h2.supervisor.TestAuth("ubuntu", "build.example", 22, nil, "SHA256:other"); err == nil || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("unpinned err = %v", err)
	}
}

func seedReady(s *Supervisor, jeanPort uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	url := "http://127.0.0.1:" + strconv.Itoa(int(jeanPort))
	s.statuses[testProfile] = TunnelStatus{ProfileID: testProfile, Status: stateReady, LocalURL: &url, LocalPort: &jeanPort}
	s.tunnelForwards[testProfile] = forwardSpec{
		user: "ubuntu", host: "build.example", sshPort: 22,
		remoteHost: "127.0.0.1", remotePort: 3456, localPort: jeanPort,
		knownHostsFile: s.knownHostsPath(),
	}
}

var nextPreviewPort atomic.Uint32

func init() { nextPreviewPort.Store(18_080) }

// forwardOnFreePort opens a preview forward on a port of a private range
// (ephemeral ports can stay busy for a moment after a probe bind), skipping
// ports in use on this computer.
func forwardOnFreePort(s *Supervisor) (uint16, error) {
	for {
		port := uint16(nextPreviewPort.Add(1))
		_, err := s.EnsurePreviewForward(testProfile, port)
		if err != nil && strings.Contains(err.Error(), "already in use") {
			continue
		}
		return port, err
	}
}

func TestPreviewRequiresAReadyTunnel(t *testing.T) {
	h := newHarness(t, "sleep", fastTiming())
	if _, err := h.supervisor.EnsurePreviewForward(testProfile, 5173); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("err = %v", err)
	}
}

func TestPreviewRefusesAPortHeldOnThisComputer(t *testing.T) {
	h := newHarness(t, "listen", fastTiming())
	seedReady(h.supervisor, 41_000)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	_, err = h.supervisor.EnsurePreviewForward(testProfile, port)
	if err == nil || !strings.Contains(err.Error(), "already in use") || !strings.Contains(err.Error(), "untouched") {
		t.Fatalf("err = %v", err)
	}
	if _, statErr := os.Stat(h.log); statErr == nil {
		t.Fatal("ssh ran for a port held locally")
	}
}

func TestPreviewRefusesTheJeanTunnelPort(t *testing.T) {
	h := newHarness(t, "sleep", fastTiming())
	seedReady(h.supervisor, 3456)
	if _, err := h.supervisor.EnsurePreviewForward(testProfile, 3456); err == nil || !strings.Contains(err.Error(), "Jean SSH tunnel") {
		t.Fatalf("err = %v", err)
	}
}

func TestPreviewReportsSSHAuthFailure(t *testing.T) {
	h := newHarness(t, "auth", fastTiming())
	seedReady(h.supervisor, 41_000)
	_, err := forwardOnFreePort(h.supervisor)
	if err == nil || !strings.Contains(err.Error(), "authentication") || strings.Contains(err.Error(), testToken) {
		t.Fatalf("err = %v", err)
	}
}

func TestPreviewForwardReachesTheRemotePortAndCanBeReleased(t *testing.T) {
	h := newHarness(t, "listen", fastTiming())
	seedReady(h.supervisor, 41_000)
	port, err := forwardOnFreePort(h.supervisor)
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + strconv.Itoa(int(port))
	if c, err := net.Dial("tcp", addr); err != nil {
		t.Fatal(err)
	} else {
		_ = c.Close()
	}
	second, err := h.supervisor.EnsurePreviewForward(testProfile, port)
	if err != nil || second != (PreviewForwardPayload{ProfileID: testProfile, RemotePort: port, LocalPort: port}) {
		t.Fatalf("second = %+v, %v", second, err)
	}
	logText, _ := os.ReadFile(h.log)
	if n := strings.Count(string(logText), " -L "); n != 1 {
		t.Fatalf("a live forward is reused, got %d spawns:\n%s", n, logText)
	}
	for _, want := range []string{"127.0.0.1:" + strconv.Itoa(int(port)) + ":127.0.0.1:" + strconv.Itoa(int(port)), "ubuntu@build.example", "StrictHostKeyChecking=yes"} {
		if !strings.Contains(string(logText), want) {
			t.Errorf("ssh args lack %q:\n%s", want, logText)
		}
	}
	if strings.Contains(string(logText), testToken) {
		t.Fatal("token reached ssh arguments")
	}

	keep := testProfile
	h.supervisor.ReleasePreviewForwards(&keep)
	if c, err := net.Dial("tcp", addr); err != nil {
		t.Fatalf("kept forward closed: %v", err)
	} else {
		_ = c.Close()
	}
	h.supervisor.ReleasePreviewForwards(nil)
	if _, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		t.Fatal("forward should close when released")
	}
}

func TestCommandsAreDesktopOnly(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"preview_ssh_host_key", "trust_ssh_host_key", "test_ssh_tunnel_auth", "start_ssh_tunnel",
		"stop_ssh_tunnel", "list_ssh_tunnel_status", "store_ssh_profile_secret", "delete_ssh_profile_secret",
		"load_ssh_profile_secrets", "ensure_ssh_preview_forward", "release_ssh_preview_forwards",
	} {
		if _, err := core.Dispatch(context.Background(), rt, name, nil); err == nil || err.Error() != "Unknown command: "+name {
			t.Errorf("%s over WebSocket: %v", name, err)
		}
	}
	local := core.WithLocal(context.Background())
	raw, err := core.Dispatch(local, rt, "list_ssh_tunnel_status", nil)
	if err != nil || string(raw) != "[]" {
		t.Fatalf("list = %s, %v", raw, err)
	}
	_, err = core.Dispatch(local, rt, "release_ssh_preview_forwards", json.RawMessage(`{"keep_profile_id":"../x"}`))
	if err == nil || err.Error() != "Invalid SSH profile id." {
		t.Fatalf("release err = %v", err)
	}
}
