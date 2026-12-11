package terminal

import (
	"runtime"
	"slices"
	"testing"
)

func TestEffectivePTYSizeClampsDegenerateAndCommandFloors(t *testing.T) {
	for _, c := range []struct {
		cols, rows       uint16
		command          bool
		wantCols, wantRo uint16
	}{
		{0, 0, false, 80, 24},
		{1, 1, false, 80, 24},
		{40, 10, false, 40, 10},
		// Command/login PTYs always get a TUI-usable floor (issue #624).
		{12, 5, true, 80, 24},
		{100, 40, true, 100, 40},
	} {
		cols, rows := effectivePTYSize(c.cols, c.rows, c.command)
		if cols != c.wantCols || rows != c.wantRo {
			t.Errorf("effectivePTYSize(%d, %d, %v) = %dx%d", c.cols, c.rows, c.command, cols, rows)
		}
	}
}

func TestWSLExecArgsBypassShellReparseAndTranslatePaths(t *testing.T) {
	args := []string{
		"--append-system-prompt-file",
		`C:\Users\John Smith\AppData\Roaming\com.jean.desktop\combined-contexts\s-terminal-context.md`,
		"--config",
		"developer_instructions=\"Run `ls > out` and $(date)\"",
	}
	want := []string{
		"-d", "Ubuntu-24.04", "--cd", "/mnt/c/repos/jean",
		// Exec mode: wsl.exe splits argv itself instead of `$SHELL -c`.
		"--exec", "bash", "-lc", `exec "$@"`, "jean-cli", "/usr/bin/claude",
		"--append-system-prompt-file",
		"/mnt/c/Users/John Smith/AppData/Roaming/com.jean.desktop/combined-contexts/s-terminal-context.md",
		"--config",
		"developer_instructions=\"Run `ls > out` and $(date)\"",
	}
	if got := wslExecArgs("Ubuntu-24.04", `C:\repos\jean`, "/usr/bin/claude", args); !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestCommandWithArgsRunsThroughInteractiveLoginShell(t *testing.T) {
	got := unixShellCommand("/bin/bash", "bun", []string{"run", "dev server", "it's-safe"})
	want := []string{"/bin/bash", "-l", "-i", "-c", `'bun' 'run' 'dev server' 'it'\''s-safe'`}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	// Without structured args the command line is passed as typed.
	if got := unixShellCommand("/bin/sh", "bun run dev", nil); got[4] != "bun run dev" {
		t.Fatalf("got %q", got)
	}
}

func TestDetectsWindowsBatchShimsCaseInsensitively(t *testing.T) {
	for path, want := range map[string]bool{
		`C:\Users\u\AppData\Roaming\npm\opencode.CMD`: true,
		`C:\tools\run.bat`:      true,
		`C:\tools\opencode.exe`: false,
		`C:\tools\opencode`:     false,
		`C:\tools.d\opencode`:   false,
	} {
		if got := isWindowsBatchFile(path); got != want {
			t.Errorf("isWindowsBatchFile(%q) = %v", path, got)
		}
	}
}

func TestTerminalLocaleOverrides(t *testing.T) {
	utf8Ctype := []string{"LC_CTYPE=" + defaultUTF8Locale()}
	for _, c := range []struct {
		name   string
		locale parentLocale
		want   []string
	}{
		{"non-UTF-8 LANG", parentLocale{lang: "C"}, utf8Ctype},
		{"unset", parentLocale{}, utf8Ctype},
		{"POSIX LANG", parentLocale{lang: "POSIX"}, utf8Ctype},
		{"UTF-8 LANG", parentLocale{lang: "en_US.UTF-8"}, nil},
		{"utf8 LANG", parentLocale{lang: "en_US.utf8"}, nil},
		{"UTF-8 LC_CTYPE", parentLocale{lang: "C", lcCtype: "C.UTF-8"}, nil},
		{"explicit LC_CTYPE", parentLocale{lang: "C", lcCtype: "C"}, nil},
		{"explicit LC_ALL", parentLocale{lang: "C", lcAll: "C"}, nil},
	} {
		if got := localeOverrides(c.locale); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBuildLaunchSetsTerminalEnvironmentAndFallsBackToTempDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix launch shape")
	}
	session := "sess-1"
	command := "bun"
	l, err := buildLaunch("/does/not/exist", &command, []string{"run", "dev"}, &session, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l.dir == "/does/not/exist" || l.dir == "" {
		t.Fatalf("dir = %q, want the temp dir fallback", l.dir)
	}
	for _, want := range []string{"TERM=xterm-256color", "COLORTERM=truecolor", "JEAN_WORKTREE_PATH=/does/not/exist", "JEAN_SESSION_ID=sess-1"} {
		if !slices.Contains(l.env, want) {
			t.Errorf("env %q lacks %s", l.env, want)
		}
	}
	if got := l.argv[len(l.argv)-1]; got != `'bun' 'run' 'dev'` {
		t.Errorf("command line = %q", got)
	}
}
