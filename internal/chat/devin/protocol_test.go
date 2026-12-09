package devin

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/acpwire"
)

func mustParse(t *testing.T, text string) any {
	t.Helper()
	v, ok := acpwire.ParseJSON(text)
	if !ok {
		t.Fatalf("invalid JSON %s", text)
	}
	return v
}

func assertJSON(t *testing.T, got any, want string) {
	t.Helper()
	if acpwire.Encode(got) != acpwire.Encode(mustParse(t, want)) {
		t.Fatalf("got %s, want %s", acpwire.Encode(got), want)
	}
}

func mustWriteFile(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadsExistingSessionsOnlyWhenSupported(t *testing.T) {
	init := mustParse(t, `{"result":{"agentCapabilities":{"loadSession":true}}}`)
	method, params, err := sessionRequest(init, "old-session", "/project")
	if err != nil || method != "session/load" {
		t.Fatalf("method %q err %v", method, err)
	}
	assertJSON(t, params, `{"cwd":"/project","mcpServers":[],"sessionId":"old-session"}`)
	if _, _, err := sessionRequest(mustParse(t, `{}`), "old-session", "/project"); err == nil {
		t.Fatal("loaded a session without the loadSession capability")
	}
	if method, _, _ := sessionRequest(mustParse(t, `{}`), "", "/project"); method != "session/new" {
		t.Fatalf("method %q", method)
	}
}

func TestResolvesCloudFileAndSkillReferencesWithoutDuplicates(t *testing.T) {
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, "skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	absolute := filepath.Join(cwd, "absolute.txt")
	message := "[File: relative.txt - Use the Read tool to view this file]\n" +
		"[Skill: skill - Read and use this skill to guide your response]\n" +
		"[File: " + absolute + " - Use the Read tool to view this file]\n" +
		"[File: relative.txt - Use the Read tool to view this file]"
	paths, err := cloudReferencePaths(message, cwd)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(cwd, "relative.txt"), filepath.Join(cwd, "skill", "SKILL.md"), absolute}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("got %v, want %v", paths, want)
	}
}

func TestRejectsCloudDirectoriesAndIgnoresNonReferenceText(t *testing.T) {
	if _, err := cloudReferencePaths("[Directory: src - Read this directory]", "/project"); err == nil || !strings.Contains(err.Error(), "individual files") {
		t.Fatalf("err %v", err)
	}
	paths, err := cloudReferencePaths("[File: ordinary text] [Skill: not a reference]", "/project")
	if err != nil || len(paths) != 0 {
		t.Fatalf("paths %v err %v", paths, err)
	}
	if _, err := cloudReferencePaths("[File:  - Use the Read tool to view this file]", "/project"); err == nil {
		t.Fatal("accepted an empty path")
	}
}
