package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoginShellPathComesFirstAndKeepsCurrentEntries(t *testing.T) {
	got := mergeLoginShellPath("/home/u/.local/share/mise/shims:/usr/bin:/bin", "/tmp/.mount_jean/usr/bin:/usr/bin:/bin")
	want := "/home/u/.local/share/mise/shims:/usr/bin:/bin:/tmp/.mount_jean/usr/bin"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMergeDropsEmptyAndDuplicateEntries(t *testing.T) {
	if got := mergeLoginShellPath("/a::/b:/a", ""); got != "/a:/b" {
		t.Fatalf("got %q", got)
	}
	if got := mergeLoginShellPath("/a", ""); got != "/a" {
		t.Fatalf("got %q", got)
	}
}

func TestLastNonEmptyLineSkipsStartupNotices(t *testing.T) {
	if got := lastNonEmptyLine("welcome!\n/usr/bin:/bin\n\n"); got != "/usr/bin:/bin" {
		t.Fatalf("got %q", got)
	}
}

func TestWithoutVolumesEntriesDropsRemovableVolumes(t *testing.T) {
	got := withoutVolumesEntries("/opt/homebrew/bin:/Volumes/Tools/bin:/usr/bin")
	if got != "/opt/homebrew/bin:/usr/bin" {
		t.Fatalf("got %q", got)
	}
}

func fnmDirWithDefaultNode(t *testing.T, root string) string {
	t.Helper()
	fnmDir := filepath.Join(root, "fnm")
	defaultDir := filepath.Join(fnmDir, "aliases", "default")
	if err := os.MkdirAll(defaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(defaultDir, "node.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return fnmDir
}

func TestAppendsFnmDefaultWhenNodeIsMissingFromPath(t *testing.T) {
	root := t.TempDir()
	fnmDir := fnmDirWithDefaultNode(t, root)
	system := filepath.Join(root, "system32")

	updated, ok := pathWithFnmDefaultNode(system, []string{filepath.Join(root, "missing-fnm"), fnmDir})
	if !ok {
		t.Fatal("fnm default should be added")
	}
	want := strings.Join([]string{system, filepath.Join(fnmDir, "aliases", "default")}, string(os.PathListSeparator))
	if updated != want {
		t.Fatalf("got %q, want %q", updated, want)
	}
}

func TestKeepsPathWhenNodeIsAlreadyOnPath(t *testing.T) {
	root := t.TempDir()
	fnmDir := fnmDirWithDefaultNode(t, root)
	nodejs := filepath.Join(root, "nodejs")
	if err := os.MkdirAll(nodejs, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodejs, "node.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := pathWithFnmDefaultNode(nodejs, []string{fnmDir}); ok {
		t.Fatal("PATH already has node.exe")
	}
}

func TestKeepsPathWhenFnmHasNoDefaultVersion(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "fnm", "aliases"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := pathWithFnmDefaultNode("", []string{filepath.Join(root, "fnm")}); ok {
		t.Fatal("no default version exists")
	}
}
