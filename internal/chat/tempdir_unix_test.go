//go:build !windows

package chat

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureAgentTempRootMakesItPrivate(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name   string
		create bool
	}{{"new", false}, {"existing-755", true}} {
		root := filepath.Join(dir, tc.name)
		if tc.create {
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := ensureAgentTempRoot(root); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		info, err := os.Stat(root)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o700 {
			t.Errorf("%s: mode = %o, want 700", tc.name, mode)
		}
	}
}

func TestEnsureAgentTempRootRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "jean")
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}
	if err := ensureAgentTempRoot(root); err == nil {
		t.Fatal("want an error for a symlink root")
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o755 {
		t.Errorf("symlink target mode changed to %o", mode)
	}
}
