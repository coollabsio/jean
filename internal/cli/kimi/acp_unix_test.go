//go:build unix

package kimi

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// fakeKimi writes a fake `kimi acp` that records its pid, answers initialize
// and authenticate with the given lines, then stays alive.
func fakeKimi(t *testing.T, init, auth string) (cli, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	cli = filepath.Join(dir, "fake-kimi")
	script := "#!/bin/sh\necho $$ > '" + pidFile + "'\nread _\nprintf '%s\\n' '" + init + "'\nread _\nprintf '%s\\n' '" + auth + "'\nexec sleep 120\n"
	writeFile(t, cli, script, 0o755)
	return cli, pidFile
}

func TestAuthCheckReapsItsCLIChild(t *testing.T) {
	cli, pidFile := fakeKimi(t,
		`{"jsonrpc":"2.0","id":1,"result":{"authMethods":[{"id":"login"}]}}`,
		`{"jsonrpc":"2.0","id":2,"result":{}}`)
	for range 3 {
		status := checkAuth(cli)
		if !status.Authenticated {
			t.Fatalf("got %+v", status)
		}
		data, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatal(err)
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		if _, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil); !errors.Is(err, syscall.ECHILD) {
			t.Fatalf("Kimi auth child %d was not reaped: %v", pid, err)
		}
	}
}

func TestAuthCheckMapsErrors(t *testing.T) {
	init := `{"jsonrpc":"2.0","id":1,"result":{}}`
	cases := map[string]string{
		`{"jsonrpc":"2.0","id":2,"error":{"message":"authentication REQUIRED"}}`: "Authentication required. Run `kimi login`.",
		`{"jsonrpc":"2.0","id":2,"error":{"message":"quota"}}`:                   "quota",
		`{"jsonrpc":"2.0","id":2,"error":{"code":7}}`:                            `{"code":7}`,
	}
	for auth, want := range cases {
		cli, _ := fakeKimi(t, init, auth)
		status := checkAuth(cli)
		if status.Authenticated || status.Error == nil || *status.Error != want {
			t.Errorf("%s: got %+v", auth, status)
		}
	}

	cli := filepath.Join(t.TempDir(), "exits")
	// Read the initialize request first, so the write never races the exit.
	writeFile(t, cli, "#!/bin/sh\nread line\nexit 0\n", 0o755)
	if status := checkAuth(cli); *status.Error != "Kimi Code ACP exited during auth check" {
		t.Fatalf("got %+v", *status.Error)
	}
	if status := checkAuth(filepath.Join(t.TempDir(), "missing")); *status.Error != "Failed to start Kimi Code ACP" {
		t.Fatalf("got %+v", *status.Error)
	}
}
