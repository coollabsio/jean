package platform

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWSLifyPathArgsTranslatesPathFlagValues(t *testing.T) {
	args := []string{
		"--print",
		"--add-dir", `C:\Users\foo\proj`,
		"--append-system-prompt-file", `\\wsl.localhost\Ubuntu-22.04\home\u\ctx.md`,
		"--model", "claude-opus-4-8[1m]",
		"--settings", `C:\Users\foo\.claude\settings.json`,
	}
	out := WSLifyPathArgs(args)
	want := map[int]string{2: "/mnt/c/Users/foo/proj", 4: "/home/u/ctx.md", 6: "claude-opus-4-8[1m]", 8: "/mnt/c/Users/foo/.claude/settings.json"}
	for i, w := range want {
		if out[i] != w {
			t.Errorf("out[%d] = %q, want %q", i, out[i], w)
		}
	}
}

func TestWSLifyPathArgsLeavesNonWindowsValues(t *testing.T) {
	for _, args := range [][]string{
		{"--add-dir", "/home/u/x"},
		{"--settings", `{"permissions":{"allow":["Read"]}}`},
	} {
		if got := WSLifyPathArgs(args); !slices.Equal(got, args) {
			t.Errorf("WSLifyPathArgs(%q) = %q", args, got)
		}
	}
}

func TestWSLifyPathArgsTranslatesForwardSlashDrivePaths(t *testing.T) {
	out := WSLifyPathArgs([]string{"--add-dir", "C:/Users/foo/proj", "--settings", `C:\Users\foo\.claude\settings.json`})
	if out[1] != "/mnt/c/Users/foo/proj" || out[3] != "/mnt/c/Users/foo/.claude/settings.json" {
		t.Fatalf("out = %q", out)
	}
}

func TestLooksLikeWindowsPathAcceptsSlashAndBackslash(t *testing.T) {
	for value, want := range map[string]bool{
		`C:\Users\foo`:                  true,
		"C:/Users/foo":                  true,
		`\\wsl.localhost\Ubuntu\home\u`: true,
		"/home/u":                       false,
		`{"permissions":{}}`:            false,
		"claude-opus-4-8[1m]":           false,
	} {
		if got := LooksLikeWindowsPath(value); got != want {
			t.Errorf("LooksLikeWindowsPath(%q) = %v", value, got)
		}
	}
}

func TestDetectWSLRuntime(t *testing.T) {
	if !detectWSLRuntime(true, false, "") || !detectWSLRuntime(false, true, "") {
		t.Fatal("environment markers must count")
	}
	if !detectWSLRuntime(false, false, "5.15.153.1-microsoft-standard-WSL2") {
		t.Fatal("a Microsoft kernel release must count")
	}
	if detectWSLRuntime(false, false, "6.8.0-52-generic") {
		t.Fatal("native Linux must not count")
	}
}

func TestNormalizeWSLConfig(t *testing.T) {
	cases := []struct {
		enabled bool
		distro  string
		want    WSLConfig
	}{
		{true, "", WSLConfig{}},
		{true, "   \t\n  ", WSLConfig{}},
		{true, "Ubuntu", WSLConfig{Enabled: true, Distro: "Ubuntu"}},
		{false, "", WSLConfig{}},
	}
	for _, c := range cases {
		if got := normalizeWSLConfig(c.enabled, c.distro); got != c.want {
			t.Errorf("normalizeWSLConfig(%v, %q) = %+v, want %+v", c.enabled, c.distro, got, c.want)
		}
	}
}

func TestWinToWSLPath(t *testing.T) {
	cases := map[string]string{
		`\\wsl.localhost\Ubuntu\home\user\project`:                     "/home/user/project",
		`\\wsl$\Ubuntu\home\user`:                                      "/home/user",
		`\\wsl.localhost\Ubuntu-22.04\home\firice\repos\idnexus`:       "/home/firice/repos/idnexus",
		`\\?\UNC\wsl.localhost\Ubuntu-22.04\home\firice\repos\idnexus`: "/home/firice/repos/idnexus",
		`\\?\C:\Users\foo\project`:                                     "/mnt/c/Users/foo/project",
		`C:\Users\foo\project`:                                         "/mnt/c/Users/foo/project",
		`\\wsl.localhost\Ubuntu`:                                       "/",
		"/home/user":                                                   "/home/user",
	}
	for in, want := range cases {
		if got := WinToWSLPath(in); got != want {
			t.Errorf("WinToWSLPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWSLToWinPath(t *testing.T) {
	if got := WSLToWinPath("/home/user/project", "Ubuntu"); got != `\\wsl.localhost\Ubuntu\home\user\project` {
		t.Errorf("home: got %q", got)
	}
	if got := WSLToWinPath("/mnt/c/Users/foo", "Ubuntu"); got != `C:\Users\foo` {
		t.Errorf("mnt: got %q", got)
	}
}

func TestIsWSLUnixPath(t *testing.T) {
	if !IsWSLUnixPath("/home/alice/.local/share/jean/gh-cli/gh") {
		t.Error("Linux absolute path")
	}
	if IsWSLUnixPath(`C:\Users\alice\AppData\Roaming\jean\gh-cli\gh.exe`) {
		t.Error("Windows path")
	}
}

func TestWSLAwareCommandDisabled(t *testing.T) {
	cmd := WSLAwareCommand("git", "/tmp", "status")
	if !strings.Contains(cmd.Path, "git") || cmd.Dir != "/tmp" || !slices.Equal(cmd.Args, []string{"git", "status"}) {
		t.Fatalf("cmd = %q in %q", cmd.Args, cmd.Dir)
	}
}

func TestCLILaunchNonWindowsIgnoresEnabledConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("off-Windows behavior")
	}
	cmd := commandFromPlan(planCLILaunch("git", "/tmp", false, true, "Ubuntu", batchCmdWrap), nil)
	if strings.Contains(cmd.Path, "wsl.exe") || !strings.Contains(cmd.Path, "git") || cmd.Dir != "/tmp" {
		t.Fatalf("cmd = %q in %q", cmd.Path, cmd.Dir)
	}
}

func assertPlan(t *testing.T, got, want cliLaunchPlan) {
	t.Helper()
	if got.Program != want.Program || !slices.Equal(got.Args, want.Args) || got.Cwd != want.Cwd {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

// CLICommand's mode: agent backends pass whole prompts (with newlines) to npm
// shims such as pi.cmd, so it must keep the `cmd.exe /C` shape.
func TestCLILaunchPlanCmdWrapModeWrapsWindowsBatchShims(t *testing.T) {
	assertPlan(t, planCLILaunch(`C:\Users\u\AppData\Roaming\npm\codex.cmd`, `C:\tmp`, true, false, "Ubuntu", batchCmdWrap),
		cliLaunchPlan{Program: "cmd.exe", Args: []string{"/C", `C:\Users\u\AppData\Roaming\npm\codex.cmd`}, Cwd: `C:\tmp`})
	assertPlan(t, planCLILaunch(`C:\tools\run.bat`, "", true, false, "Ubuntu", batchCmdWrap),
		cliLaunchPlan{Program: "cmd.exe", Args: []string{"/C", `C:\tools\run.bat`}})
}

// HostCLICommand's mode: the shim stays the program so its arguments get
// batch-safe escaping; `1.0.0&calc` must not reach cmd.exe unquoted.
func TestCLILaunchPlanEscapedModeKeepsShimAsTheProgram(t *testing.T) {
	assertPlan(t, planCLILaunch(`C:\Users\u\AppData\Roaming\npm\codex.cmd`, `C:\tmp`, true, false, "Ubuntu", batchEscaped),
		cliLaunchPlan{Program: `C:\Users\u\AppData\Roaming\npm\codex.cmd`, Cwd: `C:\tmp`})
	assertPlan(t, planCLILaunch(`C:\Program Files\nodejs\npm.cmd`, "", true, false, "Ubuntu", batchEscaped),
		cliLaunchPlan{Program: `C:\Program Files\nodejs\npm.cmd`})
}

func TestCLILaunchPlanRedirectsExtensionlessShimToItsCmdSibling(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"npm", "pi"} {
		writeFile(t, filepath.Join(dir, name), "#!/bin/sh\n")
		writeFile(t, filepath.Join(dir, name+".cmd"), "@echo off\n")
	}
	assertPlan(t, planCLILaunch(filepath.Join(dir, "npm"), "", true, false, "Ubuntu", batchEscaped),
		cliLaunchPlan{Program: filepath.Join(dir, "npm.cmd")})
	assertPlan(t, planCLILaunch(filepath.Join(dir, "pi"), "", true, false, "Ubuntu", batchCmdWrap),
		cliLaunchPlan{Program: "cmd.exe", Args: []string{"/C", filepath.Join(dir, "pi.cmd")}})
}

func TestCLILaunchPlanRoutesWindowsWSLModeThroughWSLExe(t *testing.T) {
	assertPlan(t, planCLILaunch("/home/u/.local/bin/codex", `C:\Users\u\repo`, true, true, "Ubuntu", batchCmdWrap),
		cliLaunchPlan{Program: "wsl.exe", Args: []string{"-d", "Ubuntu", "--cd", "/mnt/c/Users/u/repo", "--", "/home/u/.local/bin/codex"}})
}

func TestWSLResolvedCLILaunchPlanLoadsLoginEnvironment(t *testing.T) {
	assertPlan(t, planWSLResolvedCLILaunch("/home/linuxbrew/.linuxbrew/bin/pi", `D:\repos\jean`, true, true, "Ubuntu-22.04"),
		cliLaunchPlan{Program: "wsl.exe", Args: []string{
			"-d", "Ubuntu-22.04", "--cd", "/mnt/d/repos/jean",
			"--exec", "bash", "-lc", `exec "$@"`, "jean-cli", "/home/linuxbrew/.linuxbrew/bin/pi",
		}})
}

func TestWSLResolvedCLILaunchPlanKeepsNativeWindowsCLIBehavior(t *testing.T) {
	assertPlan(t, planWSLResolvedCLILaunch(`D:\nodejs\npm.cmd`, "", true, false, "Ubuntu-22.04"),
		cliLaunchPlan{Program: "cmd.exe", Args: []string{"/C", `D:\nodejs\npm.cmd`}})
}

func TestCLILaunchPlanUsesDirectBinaryForNormalHostExe(t *testing.T) {
	assertPlan(t, planCLILaunch(`C:\tools\codex.exe`, `C:\repo`, true, false, "Ubuntu", batchCmdWrap),
		cliLaunchPlan{Program: `C:\tools\codex.exe`, Cwd: `C:\repo`})
}

func utf16LE(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func TestDecodeUTF16LE(t *testing.T) {
	if got := decodeUTF16LE(utf16LE("Ubuntu\x00")); !strings.Contains(got, "Ubuntu") {
		t.Fatalf("got %q", got)
	}
}

func TestParseWSLDistroList(t *testing.T) {
	want := []string{"Ubuntu", "Debian"}
	withBOM := append([]byte{0xFF, 0xFE}, utf16LE("Ubuntu\r\nDebian\r\n")...)
	for name, input := range map[string][]byte{
		"bom":    withBOM,
		"no bom": utf16LE("Ubuntu\r\nDebian\r\n"),
		"utf8":   []byte("Ubuntu\nDebian\n"),
	} {
		if got := parseWSLDistroList(input); !slices.Equal(got, want) {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

func TestSelectWSLWhichCandidate(t *testing.T) {
	got, ok := selectWSLWhichCandidate("/home/u/.local/share/jean/codex-cli/codex\n/usr/bin/codex\n", "/home/u/.local/share/jean/codex-cli/codex")
	if !ok || got != "/usr/bin/codex" {
		t.Fatalf("got %q, %v", got, ok)
	}
	if got, ok := selectWSLWhichCandidate("/home/u/.local/share/jean/gh-cli/gh\n", "/home/u/.local/share/jean/gh-cli/gh"); ok {
		t.Fatalf("only the Jean-managed path exists, got %q", got)
	}
}

func TestBuildWSLWhichScriptFallsBackToHomeLocalBin(t *testing.T) {
	script := buildWSLWhichScript("claude", "")
	if !strings.Contains(script, "$HOME/.local/bin") || !strings.Contains(script, `[ -x "$candidate" ]`) {
		t.Fatalf("script = %s", script)
	}
	managed := buildWSLWhichScript("claude", "/home/o'hara/jean/claude")
	if !strings.HasPrefix(managed, `jean='/home/o'\''hara/jean/claude'; jean_real=$(readlink -f -- "$jean" 2>/dev/null || printf '%s' "$jean"); tool='claude';`) {
		t.Fatalf("script = %s", managed)
	}
}

func TestWSLRemoveScriptsQuotePaths(t *testing.T) {
	if got := wslRemovePathScript("/home/o'hara/.local/share/jean/claude-cli"); got != `rm -rf -- '/home/o'\''hara/.local/share/jean/claude-cli'` {
		t.Errorf("path: %s", got)
	}
	if got := wslRemoveFileScript("/home/o'hara/.local/share/jean/opencode-cli/opencode"); got != `rm -f -- '/home/o'\''hara/.local/share/jean/opencode-cli/opencode'` {
		t.Errorf("file: %s", got)
	}
}

func TestWSLArchKey(t *testing.T) {
	for uname, want := range map[string]string{"x86_64\n": "linux-x64", "amd64": "linux-x64", "aarch64\n": "linux-arm64", "arm64": "linux-arm64", "riscv64": ""} {
		if got, _ := wslArchKey(uname); got != want {
			t.Errorf("wslArchKey(%q) = %q, want %q", uname, got, want)
		}
	}
}

func TestUpdateWSLConfigIsANoOpBeforeInit(t *testing.T) {
	wslState.Lock()
	saved, savedInit := wslState.config, wslState.initialized
	wslState.config, wslState.initialized = WSLConfig{}, false
	wslState.Unlock()
	t.Cleanup(func() {
		wslState.Lock()
		wslState.config, wslState.initialized = saved, savedInit
		wslState.Unlock()
	})

	UpdateWSLConfig(true, "Ubuntu")
	if GetWSLConfig().Enabled {
		t.Fatal("update before init must not apply")
	}
	InitWSLConfig(true, "Ubuntu")
	UpdateWSLConfig(true, "Debian")
	if got := GetWSLConfig(); got != (WSLConfig{Enabled: true, Distro: "Debian"}) {
		t.Fatalf("got %+v", got)
	}
}
