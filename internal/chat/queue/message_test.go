package queue

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/preferences"
)

func obj(t *testing.T, fields string) map[string]any {
	t.Helper()
	return object(msg(t, fields))
}

func TestBuildWithRefsMatchesFrontendFormat(t *testing.T) {
	got, err := buildWithRefs(obj(t, `{
		"message": "Please inspect these",
		"pendingFiles": [
			{"relativePath": "src/main.rs", "sourceRootPath": "/repo/", "isDirectory": false},
			{"relativePath": "/src-tauri", "sourceRootPath": "/repo", "isDirectory": true}
		],
		"pendingSkills": [{"path": "/skills/rust-async-patterns/SKILL.md"}],
		"pendingImages": [{"path": "/tmp/screenshot.png"}],
		"pendingTextFiles": [{"path": "/tmp/notes.txt"}]
	}`))
	must(t, err)
	want := "Please inspect these\n\n" +
		"[File: /repo/src/main.rs - Use the Read tool to view this file]\n" +
		"[Directory: /repo/src-tauri - Use Glob and Read tools to explore this directory]\n\n" +
		"[Skill: /skills/rust-async-patterns/SKILL.md - Read and use this skill to guide your response]\n\n" +
		"[Image attached: /tmp/screenshot.png - Use the Read tool to view this image]\n\n" +
		"[Text file attached: /tmp/notes.txt - Use the Read tool to view this file]"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestBuildWithRefsDefaultPromptsAndErrors(t *testing.T) {
	got, err := buildWithRefs(obj(t, `{"message": "", "pendingImages": [{"path": "/tmp/image.png"}]}`))
	must(t, err)
	if want := "Please check this image and tell me what is wrong.\n\n[Image attached: /tmp/image.png - Use the Read tool to view this image]"; got != want {
		t.Fatalf("image only: %q", got)
	}
	got, err = buildWithRefs(obj(t, `{"pendingTextFiles": [{"path": "/tmp/t.txt"}]}`))
	must(t, err)
	if !strings.HasPrefix(got, textOnlyDefaultPrompt+"\n\n") {
		t.Fatalf("text only: %q", got)
	}
	for fields, want := range map[string]string{
		`{"pendingFiles": [{"isDirectory": true}]}`: "pendingFiles item missing relativePath/path",
		`{"pendingSkills": [{"name": "x"}]}`:        "pendingSkills item missing path",
		`{"pendingImages": [{}]}`:                   "pendingImages item missing path",
		`{"pendingTextFiles": [3]}`:                 "pendingTextFiles item missing path",
	} {
		if _, err := buildWithRefs(obj(t, fields)); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %s", fields, err, want)
		}
	}
}

func TestSteerableOnlyForTheBackendItWasQueuedWith(t *testing.T) {
	cases := []struct {
		fields string
		b      model.Backend
		want   bool
	}{
		{`{"message": "hello", "backend": "codex"}`, model.BackendCodex, true},
		{`{"message": "hello", "backend": "codex", "pendingImages": [{"path": "/tmp/a.png"}]}`, model.BackendCodex, true},
		// The Claude default omits backend: never steered.
		{`{"message": "hello"}`, model.BackendCodex, false},
		{`{"message": "hello", "backend": "opencode"}`, model.BackendCodex, false},
		{`{"message": "hello", "backend": "opencode", "pendingFiles": [{"path": "/a"}]}`, model.BackendOpencode, true},
		{`{"message": "hello", "backend": "claude"}`, model.BackendClaude, true},
		{`{"message": "hello", "backend": "claude"}`, model.BackendPi, false},
		{`{"message": "hello", "backend": "claude", "noSteer": true}`, model.BackendClaude, false},
		{`{"message": "hello", "backend": "grok", "pendingImages": [{"path": "/a.png"}]}`, model.BackendGrok, true},
		{`{"message": "hello", "backend": "cursor"}`, model.BackendCursor, false},
	}
	for _, c := range cases {
		if got := isSteerableFor(obj(t, c.fields), c.b); got != c.want {
			t.Errorf("%s for %s = %v", c.fields, c.b, got)
		}
	}
}

func TestApplyEditReplacesTextAndAttachmentsOnly(t *testing.T) {
	queue := []model.Value{msg(t, `{"id": "m1", "message": "original", "backend": "codex",
		"pendingImages": [{"id": "img-1", "path": "/tmp/a.png"}], "pendingFiles": [], "pendingSkills": [], "pendingTextFiles": []}`)}
	edit, err := parseEdit(json.RawMessage(`{"message": "edited", "pendingImages": [],
		"pendingFiles": [{"id": "f-1", "relativePath": "src/a.ts"}], "pendingSkills": [],
		"pendingTextFiles": [{"id": "t-1", "path": "/tmp/t.txt"}]}`))
	must(t, err)
	if !applyEdit(queue, "m1", edit) {
		t.Fatal("not applied")
	}
	want := `{"backend":"codex","id":"m1","message":"edited","pendingFiles":[{"id":"f-1","relativePath":"src/a.ts"}],"pendingImages":[],"pendingSkills":[],"pendingTextFiles":[{"id":"t-1","path":"/tmp/t.txt"}]}`
	if string(queue[0]) != want {
		t.Fatalf("got %s", queue[0])
	}
	if applyEdit(queue, "missing", edit) {
		t.Fatal("applied to a missing id")
	}
	if _, err := parseEdit(json.RawMessage(`{"message": "x", "pendingFiles": [], "pendingSkills": [], "pendingTextFiles": []}`)); err == nil ||
		err.Error() != "Invalid field 'edit': missing field `pendingImages`" {
		t.Fatalf("err = %v", err)
	}
}

func TestSendRequestFromQueuedMessage(t *testing.T) {
	e := newEnv(t)
	e.setPrefs(func(p *preferences.AppPreferences) {
		p.AILanguage = "  German "
		p.ChromeEnabled = false
		p.CustomCLIProfiles = []preferences.CustomCliProfile{{Name: "work"}}
	})

	req, err := sendRequest(e.rt, msg(t, `{"id": "q", "message": " hi ", "provider": "work", "model": " opus ",
		"thinkingLevel": "think", "effortLevel": "high", "commandAllowedTools": ["Read", "Bash(npm:*)"], "includeRecap": false}`), "")
	must(t, err)
	if req.Message != " hi " || *req.Model != "opus" || *req.CustomProfileName != "work" || *req.AILanguage != "German" ||
		*req.ChromeEnabled || *req.IncludeRecap || *req.ThinkingLevel != "think" || *req.EffortLevel != "high" {
		t.Fatalf("req = %+v", req)
	}
	if want := []string{"Bash(git:*)", "Read", "Glob", "Grep", "Bash(npm:*)"}; !slices.Equal(req.AllowedTools, want) {
		t.Fatalf("tools = %v", req.AllowedTools)
	}
	if req.ParallelExecutionPrompt == nil || *req.ParallelExecutionPrompt != preferences.DefaultParallelExecutionPrompt() {
		t.Fatalf("parallel prompt = %v", req.ParallelExecutionPrompt)
	}
	if req.Backend != nil || req.ExecutionMode != nil || req.DefaultMCPConfig {
		t.Fatalf("unset fields leaked: %+v", req)
	}
	// Go-built messages (delegation updates) ask for the session's MCP servers.
	update, err := updateMessage("done", "")
	must(t, err)
	req, err = sendRequest(e.rt, update, "")
	must(t, err)
	if !req.DefaultMCPConfig || req.MCPConfig != nil {
		t.Fatalf("delegation update req = %+v", req)
	}

	req, err = sendRequest(e.rt, msg(t, `{"message": "x", "provider": "__anthropic__", "allowAllTools": true, "chromeEnabled": true, "parallelExecutionPrompt": "custom"}`), "")
	must(t, err)
	if req.CustomProfileName != nil || req.AllowedTools != nil || !*req.ChromeEnabled || *req.ParallelExecutionPrompt != "custom" {
		t.Fatalf("req = %+v", req)
	}

	if _, err := sendRequest(e.rt, msg(t, `{"message": "  "}`), ""); err == nil || err.Error() != "queued message is empty" {
		t.Fatalf("empty: %v", err)
	}
	if _, err := sendRequest(e.rt, msg(t, `{"message": "x", "effortLevel": 7}`), ""); err == nil || !strings.HasPrefix(err.Error(), "invalid effortLevel: ") {
		t.Fatalf("bad effort: %v", err)
	}
}
