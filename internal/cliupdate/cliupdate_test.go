package cliupdate

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
)

func TestAllowlists(t *testing.T) {
	for _, cliType := range []string{"pi", "commandcode", "grok", "devin"} {
		if !slices.Contains(allowedCLITypes, cliType) {
			t.Errorf("%s should be an allowed CLI type", cliType)
		}
	}
	for _, command := range []string{"pi", "cmd", "command-code", "grok", "devin"} {
		if !slices.Contains(allowedCommands, command) {
			t.Errorf("%s should be an allowed update command", command)
		}
	}
}

func TestAllowlistKey(t *testing.T) {
	allowed := []string{"winget", "scoop", "choco", "scoop.cmd", "choco.exe", "claude.cmd", "claude.CMD", "npm.cmd", "opencode.bat"}
	for _, command := range allowed {
		if !slices.Contains(allowedCommands, allowlistKey(command)) {
			t.Errorf("%s should map onto an allowlisted updater (key %q)", command, allowlistKey(command))
		}
	}
	for in, want := range map[string]string{"npm": "npm", "/usr/local/bin/claude": "claude", "claude.exe": "claude", ".cmd": ".cmd"} {
		if got := allowlistKey(in); got != want {
			t.Errorf("allowlistKey(%q) = %q, want %q", in, got, want)
		}
	}
	for _, command := range []string{"rm.cmd", "npm.ps1"} {
		if slices.Contains(allowedCommands, allowlistKey(command)) {
			t.Errorf("%s must not be allowlisted", command)
		}
	}
}

func dispatch(t *testing.T, args string) (string, error) {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := core.Dispatch(context.Background(), rt, "run_cli_path_update", json.RawMessage(args))
	return string(out), err
}

func TestRejectsUnknownTypesAndCommands(t *testing.T) {
	cases := map[string]string{
		`{"command":"npm","args":[]}`:                                 "Missing field: cli_type",
		`{"command":"npm","cliType":"claude"}`:                        "Missing field: args",
		`{"command":"npm","args":[],"cli_type":"definitely-not-cli"}`: "Unknown CLI type: definitely-not-cli",
		`{"command":"/bin/rm","args":[],"cliType":"claude"}`:          "Disallowed update command: /bin/rm",
	}
	for args, want := range cases {
		if _, err := dispatch(t, args); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", args, err, want)
		}
	}
}

func TestRefusesWhileSessionsRun(t *testing.T) {
	startSession(t, "cliupdate-s1")
	_, err := RunCLIPathUpdate(context.Background(), "npm", nil, "claude")
	if err == nil || err.Error() != "Cannot update claude CLI while 1 session is running. Please stop all active sessions first." {
		t.Fatalf("one session: %v", err)
	}
	startSession(t, "cliupdate-s2")
	_, err = RunCLIPathUpdate(context.Background(), "npm", nil, "codex")
	if err == nil || err.Error() != "Cannot update codex CLI while 2 sessions are running. Please stop all active sessions first." {
		t.Fatalf("two sessions: %v", err)
	}
}

// startSession marks a session as running (an in-flight send) until the test ends.
func startSession(t *testing.T, id string) {
	t.Helper()
	if _, ok := registry.TryAcquireSendClaim(id); !ok {
		t.Fatalf("claim %s", id)
	}
	t.Cleanup(func() { registry.ReleaseActiveSend(id) })
}

// fakeUpdater puts an executable `npm` shell script first on PATH.
func fakeUpdater(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script updater")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "npm"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunsUpdaterAndCapturesOutput(t *testing.T) {
	fakeUpdater(t, `echo "updated $1 $2"; echo warn >&2`)
	got, err := dispatch(t, `{"command":"npm","args":["install","-g"],"cli_type":"claude"}`)
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"success":true,"stdout":"updated install -g\n","stderr":"warn\n","exit_code":0}` {
		t.Fatalf("output = %s", got)
	}
}

func TestFailedUpdateReportsDetail(t *testing.T) {
	fakeUpdater(t, `echo out; echo "  boom  " >&2; exit 3`)
	if _, err := RunCLIPathUpdate(context.Background(), "npm", nil, "claude"); err == nil || err.Error() != "Update failed: boom" {
		t.Fatalf("stderr detail: %v", err)
	}
	fakeUpdater(t, `echo " only stdout "; exit 3`)
	if _, err := RunCLIPathUpdate(context.Background(), "npm", nil, "claude"); err == nil || err.Error() != "Update failed: only stdout" {
		t.Fatalf("stdout detail: %v", err)
	}
	fakeUpdater(t, `exit 4`)
	if _, err := RunCLIPathUpdate(context.Background(), "npm", nil, "claude"); err == nil || err.Error() != "Update failed: exit code 4" {
		t.Fatalf("exit code detail: %v", err)
	}
}

func TestDetachedHelperHoldingOutputDoesNotBlock(t *testing.T) {
	// The updater exits at once but leaves a child holding stdout/stderr open.
	fakeUpdater(t, `(sleep 5) & echo done`)
	start := time.Now()
	out, err := RunCLIPathUpdate(context.Background(), "npm", nil, "claude")
	if err != nil || !strings.Contains(out.Stdout, "done") {
		t.Fatalf("out = %+v, %v", out, err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("waited %v for the detached helper", elapsed)
	}
}

func TestTimesOutStuckUpdater(t *testing.T) {
	fakeUpdater(t, `sleep 5`)
	before := updateCommandTimeout
	updateCommandTimeout = 200 * time.Millisecond
	defer func() { updateCommandTimeout = before }()
	_, err := RunCLIPathUpdate(context.Background(), "npm", nil, "claude")
	if err == nil || !strings.HasPrefix(err.Error(), "Update command 'npm' timed out after ") {
		t.Fatalf("timeout: %v", err)
	}
}
