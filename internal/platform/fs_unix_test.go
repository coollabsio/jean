//go:build unix

package platform

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileAtomicallyPreservesExistingPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomically(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	assertMode(t, path, 0o600)
}

func TestWriteFileAtomicallyGivesNewFilesTheUmaskMode(t *testing.T) {
	dir := t.TempDir()
	atomic := filepath.Join(dir, "atomic")
	plain := filepath.Join(dir, "plain")
	if err := WriteFileAtomically(atomic, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	plainInfo, _ := os.Stat(plain)
	assertMode(t, atomic, plainInfo.Mode().Perm())
}

func assertLinkKept(t *testing.T, link, target, content string) {
	t.Helper()
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Fatalf("%s is no longer a symlink (err %v)", link, err)
	}
	assertFileContent(t, target, content)
}

func assertMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode of %s = %o, want %o", path, got, want)
	}
}

func TestWriteFileAtomicallyWritesThroughAbsoluteAndRelativeLinks(t *testing.T) {
	dir := t.TempDir()
	dotfiles := filepath.Join(dir, "dotfiles")
	must(t, os.Mkdir(dotfiles, 0o755))
	target := filepath.Join(dotfiles, "config.toml")
	must(t, os.WriteFile(target, []byte("old"), 0o644))

	absolute := filepath.Join(dir, "absolute.toml")
	must(t, os.Symlink(target, absolute))
	must(t, WriteFileAtomically(absolute, []byte("absolute")))
	assertLinkKept(t, absolute, target, "absolute")

	relative := filepath.Join(dir, "relative.toml")
	must(t, os.Symlink("dotfiles/config.toml", relative))
	must(t, WriteFileAtomically(relative, []byte("relative")))
	assertLinkKept(t, relative, target, "relative")
}

func TestWriteFileAtomicallyWritesThroughLinkChainsAndSymlinkedParents(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")
	must(t, os.Mkdir(realDir, 0o755))
	target := filepath.Join(realDir, "config.toml")
	must(t, os.WriteFile(target, []byte("old"), 0o644))

	// .codex -> real, real/link.toml -> config.toml, top.toml -> .codex/link.toml
	linkedDir := filepath.Join(dir, ".codex")
	must(t, os.Symlink(realDir, linkedDir))
	must(t, os.Symlink("config.toml", filepath.Join(realDir, "link.toml")))
	top := filepath.Join(dir, "top.toml")
	must(t, os.Symlink(".codex/link.toml", top))

	must(t, WriteFileAtomically(top, []byte("chain")))
	assertLinkKept(t, top, target, "chain")
	assertLinkKept(t, filepath.Join(realDir, "link.toml"), target, "chain")

	must(t, WriteFileAtomically(filepath.Join(linkedDir, "config.toml"), []byte("parent")))
	assertLinkKept(t, linkedDir, target, "parent")
}

func TestWriteFileAtomicallyRejectsDanglingLinksAndCycles(t *testing.T) {
	dir := t.TempDir()
	dangling := filepath.Join(dir, "dangling.toml")
	must(t, os.Symlink("missing.toml", dangling))
	err := WriteFileAtomically(dangling, []byte("new"))
	if err == nil || !strings.Contains(err.Error(), "symlink to a missing file") {
		t.Fatalf("dangling: err = %v", err)
	}

	first := filepath.Join(dir, "a.toml")
	second := filepath.Join(dir, "b.toml")
	must(t, os.Symlink(second, first))
	must(t, os.Symlink(first, second))
	err = WriteFileAtomically(first, []byte("new"))
	if err == nil || !strings.Contains(err.Error(), "Failed to resolve symlink") {
		t.Fatalf("cycle: err = %v", err)
	}

	for _, link := range []string{dangling, first, second} {
		info, err := os.Lstat(link)
		if err != nil || info.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("%s was replaced", link)
		}
	}
	if Exists(filepath.Join(dir, "missing.toml")) {
		t.Fatal("missing.toml was created")
	}
}

func TestWriteFileAtomicallyWithBackupFollowsTheResolvedTarget(t *testing.T) {
	dir := t.TempDir()
	dotfiles := filepath.Join(dir, "dotfiles")
	must(t, os.Mkdir(dotfiles, 0o755))
	target := filepath.Join(dotfiles, "config.toml")
	must(t, os.WriteFile(target, []byte("old"), 0o600))
	must(t, os.Chmod(target, 0o600))
	link := filepath.Join(dir, "config.toml")
	must(t, os.Symlink(target, link))

	backup, err := WriteFileAtomicallyWithBackup(link, []byte("new"))
	if err != nil || backup == "" {
		t.Fatalf("backup = %q, err = %v", backup, err)
	}
	assertLinkKept(t, link, target, "new")
	canonicalDotfiles, _ := filepath.EvalSymlinks(dotfiles)
	if filepath.Dir(backup) != canonicalDotfiles {
		t.Fatalf("backup %s is not next to the target in %s", backup, canonicalDotfiles)
	}
	assertFileContent(t, backup, "old")
	assertMode(t, target, 0o600)
}

func TestNewAndRegularFilesKeepTheirPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "config.toml")
	if got, err := ResolveWriteTarget(path); err != nil || got != path {
		t.Fatalf("ResolveWriteTarget = %q, %v", got, err)
	}
	if backup, err := WriteFileAtomicallyWithBackup(path, []byte("first")); err != nil || backup != "" {
		t.Fatalf("create: backup = %q, err = %v", backup, err)
	}
	if got, err := ResolveWriteTarget(path); err != nil || got != path {
		t.Fatalf("ResolveWriteTarget = %q, %v", got, err)
	}
	if backup, err := WriteFileAtomicallyWithBackup(path, []byte("second")); err != nil || backup == "" {
		t.Fatalf("update: backup = %q, err = %v", backup, err)
	}
	assertFileContent(t, path, "second")
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
