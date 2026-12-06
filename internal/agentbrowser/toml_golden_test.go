package agentbrowser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTOMLEditsMatchRustToml_edit compares the Codex/Grok config edits with
// goldens produced by Rust toml_edit (testdata/rustoracle/regen.sh).
func TestTOMLEditsMatchRustTomlEdit(t *testing.T) {
	entry := mcpEntry{command: "/usr/bin/agent-browser", screenshotDir: `C:\Users\me\com.jean.desktop\browser-screenshots`}
	inputs, _ := filepath.Glob("testdata/toml/*.toml")
	if len(inputs) == 0 {
		t.Fatal("no TOML cases")
	}
	for _, input := range inputs {
		name := strings.TrimSuffix(filepath.Base(input), ".toml")
		content, err := os.ReadFile(input)
		if err != nil {
			t.Fatal(err)
		}
		for kind, run := range map[string]func() string{
			"install": func() string { return tomlInstallResult(t, content, entry, false) },
			"grok":    func() string { return tomlInstallResult(t, content, entry, true) },
			"remove":  func() string { return tomlRemoveResult(t, content) },
		} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				// A .go.out file records a deliberate deviation from toml_edit.
				want, err := os.ReadFile(filepath.Join("testdata", "toml", name+"."+kind+".go.out"))
				if err != nil {
					want, err = os.ReadFile(filepath.Join("testdata", "toml", name+"."+kind+".rust.out"))
				}
				if err != nil {
					t.Fatal(err)
				}
				got := run()
				if strings.HasPrefix(string(want), "PANIC") || strings.HasPrefix(string(want), "ERROR") {
					if !strings.HasPrefix(got, "ERROR") {
						t.Fatalf("Rust failed (%q), Go wrote:\n%s", want, got)
					}
					return
				}
				if got != string(want) {
					t.Fatalf("mismatch\n--- input\n%s\n--- got\n%s\n--- want (toml_edit)\n%s", content, got, want)
				}
			})
		}
	}
}

func tomlInstallResult(t *testing.T, content []byte, entry mcpEntry, grok bool) string {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := installTOMLServer(path, entry, "Codex", grok); err != nil {
		return "ERROR: " + err.Error() + "\n"
	}
	data, _ := os.ReadFile(path)
	return string(data)
}

func tomlRemoveResult(t *testing.T, content []byte) string {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	_, ok, err := removeTOMLServer(path)
	if err != nil {
		return "ERROR: " + err.Error() + "\n"
	}
	if !ok {
		return "UNCHANGED\n"
	}
	data, _ := os.ReadFile(path)
	return string(data)
}
