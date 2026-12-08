package aiops

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/projects"
)

func issueMap(pr uint32, keyword string, numbers ...uint32) projects.PRIssueRefsMap {
	return projects.PRIssueRefsMap{pr: projects.IssueGroups{keyword: numbers}}
}

func TestAugmentPRReferencesInBody(t *testing.T) {
	refs := issueMap(9503, "fixes", 9501, 9504)
	cases := []struct {
		name, body string
		refs       projects.PRIssueRefsMap
		want       string
	}{
		{"adds missing refs", "- Added support (#9503)", refs, "- Added support (#9503, fixes #9501, #9504)"},
		{"replaces partial refs", "- Added support (#9503, fixes #9501)", refs, "- Added support (#9503, fixes #9501, #9504)"},
		{"appends unreferenced PRs", "- Added support", issueMap(9503, "fixes", 9501), "- Added support\n\nRelated issue references:\n- (#9503, fixes #9501)"},
		{"leaves unknown PRs", "- Added support (#9503)", projects.PRIssueRefsMap{}, "- Added support (#9503)"},
	}
	for _, c := range cases {
		if got := augmentPRReferencesInBody(c.body, c.refs); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestFormatRelatedPullRequests(t *testing.T) {
	if got := formatRelatedPullRequests(issueMap(9503, "fixes", 9501, 9504)); got != "- PR #9503: use exact reference `(#9503, fixes #9501, #9504)`" {
		t.Errorf("got %q", got)
	}
	if got := formatRelatedPullRequests(nil); !strings.HasPrefix(got, "No merged pull requests") {
		t.Errorf("empty: %q", got)
	}
}

func TestParseGrokReleaseNotes(t *testing.T) {
	r, err := parseGrokReleaseNotesResponse(`{
		"title": "v0.1.67 — Grok improvements",
		"features": ["Added Grok image attachments."],
		"fixes": ["Fixed the Grok model picker."],
		"improvements": ["Improved release generation."]
	}`)
	if err != nil || r.Title != "v0.1.67 — Grok improvements" ||
		r.Body != "## Features\n\n- Added Grok image attachments.\n\n## Fixes\n\n- Fixed the Grok model picker.\n\n## Improvements\n\n- Improved release generation." {
		t.Fatalf("categorized: %+v %v", r, err)
	}
	r, err = parseGrokReleaseNotesResponse(`{"title":"v0.1.67","body":"## Fixes\n\n- Fixed release generation."}`)
	if err != nil || r.Title != "v0.1.67" || r.Body != "## Fixes\n\n- Fixed release generation." {
		t.Fatalf("direct: %+v %v", r, err)
	}
	if _, err := parseGrokReleaseNotesResponse(`{"title":"x"}`); err == nil || !strings.Contains(err.Error(), "body") {
		t.Fatalf("empty categories should report the direct error: %v", err)
	}
}

func TestExtractJSONObjectFromText(t *testing.T) {
	got, err := extractJSONObjectFromText("Sure! {\"a\":\"}{\",\"b\":{\"c\":1}} trailing {")
	if err != nil || got != `{"a":"}{","b":{"c":1}}` {
		t.Fatalf("got %q %v", got, err)
	}
	for text, want := range map[string]string{
		"   ":           "Empty response from backend",
		"no json here":  "No valid JSON object found in response",
		"{not: valid}":  "Found JSON-like object but failed to parse",
		"} stray {open": "No valid JSON object found in response",
	} {
		if _, err := extractJSONObjectFromText(text); err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %s", text, err, want)
		}
	}
}

func TestListGitHubReleases(t *testing.T) {
	h := newHarness(t)
	repo := t.TempDir()
	calls := fakeGh(t, h.rt, `echo '[{"tagName":"v1.0.0","name":"One","publishedAt":"2026-01-01T00:00:00Z","isLatest":true,"isDraft":false,"isPrerelease":false}]'`)
	got := h.mustCall("list_github_releases", map[string]any{"projectPath": repo})
	if got != `[{"tagName":"v1.0.0","name":"One","publishedAt":"2026-01-01T00:00:00Z","isLatest":true,"isDraft":false,"isPrerelease":false}]` {
		t.Fatalf("got %s", got)
	}
	if lines := readLines(t, calls); len(lines) != 1 || lines[0] != "release list --json tagName,name,publishedAt,isLatest,isDraft,isPrerelease --limit 30" {
		t.Fatalf("gh calls %q", lines)
	}

	fakeGh(t, h.rt, "echo 'HTTP 404' >&2; exit 1")
	if _, err := h.call("list_github_releases", map[string]any{"projectPath": repo}); err == nil || err.Error() != "Failed to list releases: HTTP 404\n" {
		t.Fatalf("failure: %v", err)
	}
	if _, err := h.call("list_github_releases", map[string]any{}); err == nil || err.Error() != "Missing field: project_path" {
		t.Fatalf("missing arg: %v", err)
	}
}

func TestGenerateReleaseNotes(t *testing.T) {
	h := newHarness(t)
	repo, _ := gitRepoWithOrigin(t)
	git(t, repo, "tag", "v1.0.0")
	writeFile(t, filepath.Join(repo, "a.txt"), "a\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "feat: add a (#5)")
	h.writePreferences(`{"magic_prompt_backends":{"release_notes_backend":"codex"}}`)
	ghCalls := fakeGh(t, h.rt, `case "$1 $2" in
"pr list") echo '[{"number":5,"title":"Add a","body":"Fixes #3","closingIssuesReferences":[],"mergeCommit":null}]' ;;
"pr view") echo '{"commits":[]}' ;;
*) exit 1 ;;
esac`)
	shots := setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"title":"v1.1.0","body":"## Features\n\n- Added a (#5)"}`, nil
	})

	got := h.mustCall("generate_release_notes", map[string]any{
		"projectPath": repo, "tag": "v1.0.0", "releaseName": "One", "reasoningEffort": "high",
	})
	if got != `{"title":"v1.1.0","body":"## Features\n\n- Added a (#5, fixes #3)"}` {
		t.Fatalf("got %s", got)
	}
	calls := shots()
	if len(calls) != 1 {
		t.Fatalf("one-shots %d", len(calls))
	}
	c := calls[0]
	if c.backend != model.BackendCodex || c.req.Model != "sonnet" || c.req.Effort != "high" || c.req.WorkingDir != repo || c.req.JSONSchema != releaseNotesSchema {
		t.Errorf("request %+v on %v", c.req, c.backend)
	}
	for _, want := range []string{"since the `v1.0.0` release (One)", "feat: add a (#5)", "- PR #5: use exact reference `(#5, fixes #3)`"} {
		if !strings.Contains(c.req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, c.req.Prompt)
		}
	}
	if lines := readLines(t, ghCalls); len(lines) == 0 || !strings.HasPrefix(lines[0], "pr list --state merged --limit 200 --search merged:>=") {
		t.Errorf("gh calls %q", lines)
	}

	// Backend failures and unparsable replies surface as errors.
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "", errors.New("Codex CLI not installed")
	})
	if _, err := h.call("generate_release_notes", map[string]any{"projectPath": repo, "tag": "v1.0.0", "releaseName": "One"}); err == nil || err.Error() != "Codex CLI not installed" {
		t.Errorf("backend error: %v", err)
	}
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) { return `{"title":"x"}`, nil })
	if _, err := h.call("generate_release_notes", map[string]any{"projectPath": repo, "tag": "v1.0.0", "releaseName": "One"}); err == nil || err.Error() != "Failed to parse release notes: missing field `body`" {
		t.Errorf("parse error: %v", err)
	}
}

func TestGenerateReleaseNotesRejectsEmptyRangeAndOptionTags(t *testing.T) {
	h := newHarness(t)
	repo, _ := gitRepoWithOrigin(t)
	git(t, repo, "tag", "v1.0.0")
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		t.Fatal("no one-shot expected")
		return "", nil
	})
	if _, err := h.call("generate_release_notes", map[string]any{"projectPath": repo, "tag": "v1.0.0", "releaseName": "One"}); err == nil || err.Error() != "No changes found since v1.0.0" {
		t.Errorf("empty range: %v", err)
	}
	out := filepath.Join(t.TempDir(), "pwned")
	if _, err := h.call("generate_release_notes", map[string]any{"projectPath": repo, "tag": "--output=" + out, "releaseName": "x"}); err == nil || !strings.HasPrefix(err.Error(), "Invalid tag") {
		t.Errorf("option tag: %v", err)
	}
}

func TestTruncateReleaseCommits(t *testing.T) {
	short := strings.Repeat("é", 100)
	if truncateReleaseCommits(short) != short {
		t.Error("short log changed")
	}
	long := strings.Repeat("é", 30_000) // 60,000 bytes, 30,000 chars: over the byte limit, under the char cut.
	if got := truncateReleaseCommits(long); got != long+"\n\n[... truncated, 60000 total characters]" {
		t.Errorf("long log: %q", got[len(got)-60:])
	}
	ascii := strings.Repeat("a", 50_001)
	if got := truncateReleaseCommits(ascii); got != ascii[:50_000]+"\n\n[... truncated, 50001 total characters]" {
		t.Error("ascii cut")
	}
}

func TestCheckpointRestoreHookUsesDefaultBackendAndExtractsJSON(t *testing.T) {
	h := newHarness(t)
	h.writePreferences(`{"default_backend":"pi"}`)
	shots := setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return "Sure!\n{\"summary\":\"ok\",\"files\":[]}\n", nil
	})
	effort := "low"
	got, err := projects.GenerateCheckpointRestoreJSON(h.rt, projects.CheckpointRestoreRequest{
		Prompt: "undo", Model: "sonnet", Schema: projects.CheckpointRestoreSchema,
		WorktreeID: "wt-unknown", WorkingDir: "/tmp/wt", ReasoningEffort: &effort,
	})
	if err != nil || got != `{"summary":"ok","files":[]}` {
		t.Fatalf("got %q %v", got, err)
	}
	c := shots()[0]
	if c.backend != model.BackendPi || c.req.Prompt != "undo" || c.req.Effort != "low" || c.req.WorkingDir != "/tmp/wt" ||
		c.req.Claude.Tools == nil || *c.req.Claude.Tools != "" {
		t.Errorf("request %+v on %v", c.req, c.backend)
	}
}
