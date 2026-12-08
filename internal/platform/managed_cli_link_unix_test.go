//go:build unix

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLauncherIsRepairedAfterManagedTargetChanges(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	link := filepath.Join(dir, "tool")
	must(t, os.WriteFile(first, []byte("one"), 0o644))
	must(t, os.WriteFile(second, []byte("two"), 0o644))

	must(t, createOrReplaceLauncher(link, first))
	if got, _ := os.Readlink(link); got != first {
		t.Fatalf("link -> %q, want %q", got, first)
	}
	must(t, createOrReplaceLauncher(link, second))
	if got, _ := os.Readlink(link); got != second {
		t.Fatalf("link -> %q, want %q", got, second)
	}
}

func TestLauncherNeverReplacesARegularFile(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "tool")
	must(t, os.WriteFile(link, []byte("user script"), 0o755))
	err := createOrReplaceLauncher(link, filepath.Join(dir, "managed"))
	if err == nil || !strings.Contains(err.Error(), "Refusing to replace non-symlink launcher") {
		t.Fatalf("err = %v", err)
	}
	assertFileContent(t, link, "user script")
}
