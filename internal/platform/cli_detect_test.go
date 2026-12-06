package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func assertCandidate(t *testing.T, output string, preferWindows bool, managed, want string) {
	t.Helper()
	got, ok := SelectCLICandidate(output, preferWindows, managed)
	if !ok || got != want {
		t.Fatalf("SelectCLICandidate = %q, %v; want %q", got, ok, want)
	}
}

func TestWindowsPathDetectionPrefersNpmCmdWhenNoExeShimExists(t *testing.T) {
	// `where npm` on a stock Node.js install has no npm.exe (issue #675).
	output := "C:\\Program Files\\nodejs\\npm\r\nC:\\Program Files\\nodejs\\npm.cmd\r\nC:\\Program Files\\nodejs\\npm.ps1\r\n"
	assertCandidate(t, output, true, "", `C:\Program Files\nodejs\npm.cmd`)
}

func TestWindowsPathDetectionAcceptsALoneNpxCmdShim(t *testing.T) {
	assertCandidate(t, "C:\\Program Files\\nodejs\\npx.cmd\r\n", true, "", `C:\Program Files\nodejs\npx.cmd`)
}

func TestWindowsPathDetectionPrefersCmdShimOverExtensionlessNpmShim(t *testing.T) {
	output := `C:\Users\u\AppData\Roaming\npm\opencode
C:\Users\u\AppData\Roaming\npm\opencode.cmd
C:\Users\u\AppData\Roaming\npm\opencode.ps1`
	assertCandidate(t, output, true, "", `C:\Users\u\AppData\Roaming\npm\opencode.cmd`)
}

func TestWindowsPathDetectionPrefersNpmCmdForVersionManagerShims(t *testing.T) {
	for _, dir := range []string{
		`C:\Users\u\AppData\Local\nvs\default`,
		`C:\Program Files\nodejs`,
		`C:\Users\u\AppData\Roaming\nvm\nodejs`,
		`C:\Users\u\AppData\Local\fnm\active\installation`,
	} {
		output := dir + `\npm` + "\n" + dir + `\npm.cmd` + "\n" + dir + `\npm.ps1`
		assertCandidate(t, output, true, "", dir+`\npm.cmd`)
	}
}

func TestWindowsPathDetectionPrefersExeOverCmd(t *testing.T) {
	assertCandidate(t, "C:\\tools\\opencode.cmd\nC:\\tools\\opencode.exe", true, "", `C:\tools\opencode.exe`)
}

func TestWindowsPathDetectionPrefersBatchOverExtensionlessAndPs1(t *testing.T) {
	output := `C:\Users\u\AppData\Roaming\npm\codex
C:\Users\u\AppData\Roaming\npm\codex.ps1
C:\Users\u\AppData\Roaming\npm\codex.bat`
	assertCandidate(t, output, true, "", `C:\Users\u\AppData\Roaming\npm\codex.bat`)
}

func TestUnixPathDetectionKeepsFirstCandidate(t *testing.T) {
	assertCandidate(t, "/usr/local/bin/opencode\n/opt/bin/opencode", false, "", "/usr/local/bin/opencode")
}

func TestPathDetectionSkipsJeanManagedCandidateBeforeRanking(t *testing.T) {
	output := `C:\Users\u\AppData\Roaming\jean\codex-cli\codex.exe
C:\Users\u\AppData\Roaming\npm\codex
C:\Users\u\AppData\Roaming\npm\codex.cmd`
	assertCandidate(t, output, true, `C:\Users\u\AppData\Roaming\jean\codex-cli\codex.exe`, `C:\Users\u\AppData\Roaming\npm\codex.cmd`)
}

func TestPathDetectionFindsNothingInEmptyOutput(t *testing.T) {
	if got, ok := SelectCLICandidate("\r\n\n", true, ""); ok {
		t.Fatalf("got %q", got)
	}
}

func TestPreferWindowsExecutableSiblingResolvesCmdWhenExtensionlessIsSelected(t *testing.T) {
	dir := t.TempDir()
	extensionless := filepath.Join(dir, "codex")
	cmd := filepath.Join(dir, "codex.cmd")
	writeFile(t, extensionless, "#!/usr/bin/env node\n")
	writeFile(t, cmd, "@echo off\n")
	if got := PreferWindowsExecutableSibling(extensionless); got != cmd {
		t.Fatalf("got %q, want %q", got, cmd)
	}
}

func TestPreferWindowsExecutableSiblingKeepsExistingExtension(t *testing.T) {
	if got := PreferWindowsExecutableSibling(`C:\tools\codex.exe`); got != `C:\tools\codex.exe` {
		t.Fatalf("got %q", got)
	}
}

func TestPathToolCommandSpawnsTheBareToolOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows resolves the .cmd shim")
	}
	// No which probe, no shell wrapper: the kernel resolves PATH itself.
	cmd := PathToolCommand("npm")
	if len(cmd.Args) != 1 || cmd.Args[0] != "npm" {
		t.Fatalf("Args = %q", cmd.Args)
	}
}

func TestWSLDetectPackageManager(t *testing.T) {
	cases := map[string]string{
		"/home/linuxbrew/.linuxbrew/bin/gh":                                   "homebrew",
		"/home/u/.bun/install/global/node_modules/@openai/codex/bin/codex.js": "bun",
		"/usr/lib/node_modules/@anthropic-ai/claude-code/bin/claude":          "npm",
		"/home/u/.cargo/bin/foo":                                              "cargo",
		"/usr/bin/gh":                                                         "",
	}
	for path, want := range cases {
		if got := WSLDetectPackageManager(path); got != want {
			t.Errorf("WSLDetectPackageManager(%q) = %q, want %q", path, got, want)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
