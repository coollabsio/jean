package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPackageManagerFromPathMapsWindowsPackageManagers(t *testing.T) {
	cases := map[string]string{
		`C:/Users/me/AppData/Local/Microsoft/WinGet/Packages/GitHub.cli_abc/gh.exe`: "winget",
		`C:/Users/me/scoop/apps/gh/current/bin/gh.exe`:                              "scoop",
		`C:/ProgramData/chocolatey/bin/gh.exe`:                                      "choco",
		`C:/Program Files/GitHub CLI/gh.exe`:                                        "",
	}
	for path, want := range cases {
		if got := packageManagerFromPath(path); got != want {
			t.Errorf("packageManagerFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestPackageManagerFromPathKeepsUnixPackageManagers(t *testing.T) {
	cases := map[string]string{
		"/opt/homebrew/bin/gh": "homebrew",
		"/home/me/.bun/install/global/node_modules/@openai/codex/bin/codex.js": "bun",
		"/usr/lib/node_modules/opencode/bin/opencode":                          "npm",
	}
	for path, want := range cases {
		if got := packageManagerFromPath(path); got != want {
			t.Errorf("packageManagerFromPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestShellEscapeQuotesEmbeddedSingleQuotes(t *testing.T) {
	if got, want := ShellEscape("o'hara"), `'o'\''hara'`; got != want {
		t.Fatalf("ShellEscape = %s, want %s", got, want)
	}
}

// repoGoSources returns every Go file under internal/ and cmd/, keyed by its
// repository-relative path.
func repoGoSources(t *testing.T) map[string]string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]string{}
	for _, top := range []string{"internal", "cmd"} {
		_ = filepath.WalkDir(filepath.Join(root, top), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			sources[filepath.ToSlash(rel)] = string(data)
			return nil
		})
	}
	if len(sources) == 0 {
		t.Fatal("audit scanned no Go sources")
	}
	return sources
}

func lineOf(source string, offset int) int { return strings.Count(source[:offset], "\n") + 1 }

// Every cmd.exe launch must be silent, or a console window flashes on
// Windows (issue #588). Browser launches belong in OpenURLInBrowser.
func TestCmdExeLaunchesUseSilentHelpers(t *testing.T) {
	// Built at runtime so this file cannot match its own needles.
	raw := regexp.MustCompile(`exec\.Command(Context)?\(` + `(ctx, )?"cmd(\.exe)?"`)
	start := fmt.Sprintf(`"/%s", "%s"`, "c", "start")
	var violations []string
	for rel, source := range repoGoSources(t) {
		for _, loc := range raw.FindAllStringIndex(source, -1) {
			violations = append(violations, fmt.Sprintf("%s:%d: raw cmd.exe launch; use platform.SilentCommand", rel, lineOf(source, loc[0])))
		}
		if rel == "internal/platform/process.go" {
			continue
		}
		for i := strings.Index(source, start); i >= 0; {
			violations = append(violations, fmt.Sprintf("%s:%d: cmd /c start URL launcher; use platform.OpenURLInBrowser", rel, lineOf(source, i)))
			next := strings.Index(source[i+1:], start)
			if next < 0 {
				break
			}
			i += next + 1
		}
	}
	if len(violations) > 0 {
		t.Fatalf("unsilenced Windows cmd.exe launches (issue #588):\n%s", strings.Join(violations, "\n"))
	}
}

// Windows ships npm and npx as .cmd shims that need resolving and batch-safe
// escaping, so they go through PathToolCommand (issue #675).
func TestNpmAndNpxAreNeverSpawnedAsBareProgramNames(t *testing.T) {
	var needles []string
	for _, tool := range []string{"npm", "npx"} {
		for _, fn := range []string{"SilentCommand", "exec.Command"} {
			needles = append(needles, fmt.Sprintf(`%s("%s"`, fn, tool))
		}
	}
	var violations []string
	for rel, source := range repoGoSources(t) {
		for _, needle := range needles {
			if i := strings.Index(source, needle); i >= 0 {
				violations = append(violations, fmt.Sprintf("%s:%d: %s; use platform.PathToolCommand", rel, lineOf(source, i), needle))
			}
		}
	}
	if len(violations) > 0 {
		t.Fatalf("bare npm/npx spawns (issue #675):\n%s", strings.Join(violations, "\n"))
	}
}
