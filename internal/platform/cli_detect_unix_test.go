//go:build unix

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnixLoginShellDetectionFindsCLIMissingFromProcessPath(t *testing.T) {
	dir := t.TempDir()
	codex := filepath.Join(dir, "codex")
	must(t, os.WriteFile(codex, []byte("#!/bin/sh\n"), 0o755))
	shell := filepath.Join(dir, "login-shell")
	must(t, os.WriteFile(shell, []byte(fmt.Sprintf("#!/bin/sh\nprintf 'startup notice\\n%s\\n'\n", codex)), 0o755))

	got, ok := findCLIInUnixLoginShell("codex", shell, "")
	if !ok || got != codex {
		t.Fatalf("got %q, %v; want %q", got, ok, codex)
	}
	if _, ok := findCLIInUnixLoginShell("codex", shell, codex); ok {
		t.Fatal("the Jean-managed binary must be skipped")
	}
}

func TestPathToolCommandRunsARealPathToolOffWindows(t *testing.T) {
	out, err := PathToolCommand("echo", "jean").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "jean" {
		t.Fatalf("got %q", got)
	}
}

func TestDetectCLIInPathReportsPathAndVersion(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "jeantool")
	must(t, os.WriteFile(tool, []byte("#!/bin/sh\necho 'jeantool 1.2.3'\n"), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	got := DetectCLIInPath("jeantool", "", "")
	if !got.Found || got.Path != tool || got.Version != "jeantool 1.2.3" {
		t.Fatalf("got %+v", got)
	}
}
