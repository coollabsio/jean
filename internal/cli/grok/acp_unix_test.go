//go:build unix

package grok

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// fakeACP writes a fake `grok agent stdio` that records its pid, answers
// initialize with init and authenticate with auth, then stays alive.
func fakeACP(t *testing.T, init, auth string) (cli, pidFile string) {
	t.Helper()
	dir := t.TempDir()
	pidFile = filepath.Join(dir, "pid")
	cli = filepath.Join(dir, "fake-grok")
	script := "#!/bin/sh\necho $$ > '" + pidFile + "'\nread _\nprintf '%s\\n' 'noise' '" + init + "'\nread _\nprintf '%s\\n' '" + auth + "'\nexec sleep 120\n"
	if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return cli, pidFile
}

func assertReaped(t *testing.T, pidFile string) {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(string(must(os.ReadFile(pidFile)))))
	if err != nil {
		t.Fatal(err)
	}
	_, err = syscall.Wait4(pid, nil, syscall.WNOHANG, nil)
	if !errors.Is(err, syscall.ECHILD) {
		t.Fatalf("Grok auth child %d was not reaped: %v", pid, err)
	}
}

func TestACPAuthSucceedsAndReapsChild(t *testing.T) {
	t.Setenv("XAI_API_KEY", "")
	cli, pidFile := fakeACP(t,
		`{"jsonrpc":"2.0","id":1,"result":{"authMethods":[{"id":"cached_token"}]}}`,
		`{"jsonrpc":"2.0","id":2,"result":{}}`)
	for range 3 {
		status := checkAuthViaACP(cli)
		if !status.Authenticated || status.Error != nil {
			t.Fatalf("got %+v", status)
		}
		assertReaped(t, pidFile)
	}
}

func TestACPAuthReportsErrors(t *testing.T) {
	t.Setenv("XAI_API_KEY", "")
	cli, pidFile := fakeACP(t,
		`{"jsonrpc":"2.0","id":1,"result":{"authMethods":[{"id":"cached_token"}]}}`,
		`{"jsonrpc":"2.0","id":2,"error":{"message":"expired","code":-32000}}`)
	status := checkAuthViaACP(cli)
	if status.Authenticated || *status.Error != `{"code":-32000,"message":"expired"}` {
		t.Fatalf("got %+v", status)
	}
	assertReaped(t, pidFile)

	cli, _ = fakeACP(t, `{"jsonrpc":"2.0","id":1,"result":{"authMethods":[{"id":"xai.api_key"}]}}`, `{}`)
	status = checkAuthViaACP(cli)
	if status.Authenticated || *status.Error != "Run `grok login` first, or set XAI_API_KEY." {
		t.Fatalf("got %+v", status)
	}

	status = checkAuthViaACP(filepath.Join(t.TempDir(), "missing"))
	if status.Authenticated || !strings.HasPrefix(*status.Error, "Failed to spawn Grok ACP: ") {
		t.Fatalf("got %+v", status)
	}
}
