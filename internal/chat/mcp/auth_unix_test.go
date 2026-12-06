//go:build unix

package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestLoginRequiresNoBrowserSupportAndUsesProjectDirectory(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "fake-cli")
	writeScript(t, binary, `[ "$(pwd -P)" = "$(cd "$(dirname "$0")" && pwd -P)" ] || exit 1
[ "$*" = 'mcp login --help' ] || exit 1
echo 'Options: --no-browser'
`)
	if err := checkLoginSupport(binary, dir); err != nil {
		t.Fatalf("supported CLI rejected: %v", err)
	}
	writeScript(t, binary, "echo 'Unknown command: login'\n")
	if err := checkLoginSupport(binary, dir); err == nil || !strings.Contains(err.Error(), "Update") {
		t.Fatalf("old CLI: %v", err)
	}
	writeScript(t, binary, "echo '--no-browser'\nexit 1\n")
	if err := checkLoginSupport(binary, dir); err == nil {
		t.Fatal("failing --help accepted")
	}
	if err := checkLoginSupport(filepath.Join(dir, "missing"), dir); err == nil || !strings.Contains(err.Error(), "Could not check") {
		t.Fatalf("missing binary: %v", err)
	}
}

// configure installs a fake claude CLI and a lister that reports orbit-dev.
func configure(t *testing.T) (*core.Runtime, string, string) {
	t.Helper()
	reset(t)
	rt, _ := newRuntime(t)
	dir := t.TempDir()
	binary := filepath.Join(t.TempDir(), "claude")
	writeScript(t, binary, "case \"$*\" in\n'mcp login --help') echo '--no-browser';;\n*) exit 1;;\nesac\n")
	RegisterLoginBinary("claude", func(*core.Runtime) (string, error) { return binary, nil })
	SetServerLister(func(_ context.Context, _ *core.Runtime, backend, wt string) ([]ServerInfo, error) {
		if backend != "claude" || wt != dir {
			t.Errorf("listed %s in %s", backend, wt)
		}
		return []ServerInfo{{Name: "orbit-dev", Backend: "claude"}}, nil
	})
	return rt, dir, binary
}

func TestPrepareLoginDispatchAcceptsCamelOrSnakeKeys(t *testing.T) {
	rt, dir, binary := configure(t)
	for _, keys := range [][2]string{{"serverName", "worktreePath"}, {"server_name", "worktree_path"}} {
		args, _ := json.Marshal(map[string]string{"backend": "claude", keys[0]: "orbit-dev", keys[1]: dir})
		raw, err := core.Dispatch(context.Background(), rt, "prepare_mcp_login", args)
		if err != nil {
			t.Fatalf("%v: %v", keys, err)
		}
		var got PreparedLogin
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		want := PreparedLogin{Command: binary, CommandArgs: []string{"mcp", "login", "--no-browser", "orbit-dev"}, WorktreePath: dir}
		if got.Command != want.Command || got.WorktreePath != want.WorktreePath || strings.Join(got.CommandArgs, " ") != strings.Join(want.CommandArgs, " ") {
			t.Fatalf("%v: got %+v", keys, got)
		}
	}
}

func TestPrepareLoginRejectsUnconfiguredServer(t *testing.T) {
	rt, dir, _ := configure(t)
	_, err := PrepareLogin(context.Background(), rt, "claude", "missing-server", dir)
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v", err)
	}
}
