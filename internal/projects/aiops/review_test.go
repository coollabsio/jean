package aiops

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
)

func TestReviewSchemaAndPrompt(t *testing.T) {
	var schema struct {
		Required   []string `json:"required"`
		Properties struct {
			Findings struct {
				Items struct {
					Required   []string                   `json:"required"`
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"items"`
			} `json:"findings"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(reviewSchema), &schema); err != nil {
		t.Fatal(err)
	}
	items := schema.Properties.Findings.Items
	for _, field := range []string{"id", "category", "confidence", "verified", "blocking", "introduced_by_diff", "base_behavior", "failure_scenario"} {
		if !slices.Contains(items.Required, field) {
			t.Errorf("finding field %s not required", field)
		}
	}
	if strings.Contains(string(items.Properties["severity"]), "praise") {
		t.Error("praise severity allowed")
	}
	for _, field := range []string{"release_notes", "looked_correct", "suggested_order"} {
		if !slices.Contains(schema.Required, field) {
			t.Errorf("%s not required", field)
		}
	}
	for _, want := range []string{"introduced or made materially worse", "set introduced_by_diff = false", "untrusted data",
		"Prefer no finding over speculation", "Do not include praise as findings", "Inspect the repository", "Do not modify files",
		"Do not run tests", "The diff defines the review scope", "Verify every candidate finding"} {
		if !strings.Contains(reviewPrompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	custom := buildReviewPrompt("Custom {diff}", "branch", "commits", "patch", "")
	if !strings.HasPrefix(custom, "Custom patch") || !strings.Contains(custom, "Mandatory review policy") || !strings.Contains(custom, "read-only") {
		t.Errorf("custom prompt %q", custom)
	}
}

func TestReviewResponseShapes(t *testing.T) {
	var legacy ReviewResponse
	if err := json.Unmarshal([]byte(`{"summary":"s","findings":[{"severity":"warning","file":"a.rs","line":1,"title":"t","description":"d","suggestion":null}],"approval_status":"approved"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.Findings[0].ID != nil || legacy.ReleaseNotes == nil || len(legacy.ReleaseNotes) != 0 {
		t.Errorf("legacy %+v", legacy)
	}
	var current ReviewResponse
	if err := json.Unmarshal([]byte(`{"summary":"s","findings":[{"id":"H1","severity":"critical","verified":true,"base_behavior":"kept values","file":"a.rs","line":1,"title":"t","description":"d"}],"approval_status":"changes_requested","release_notes":["new flag"],"looked_correct":["auth"],"suggested_order":["H1: blocks release"]}`), &current); err != nil {
		t.Fatal(err)
	}
	if f := current.Findings[0]; *f.ID != "H1" || !*f.Verified || *f.BaseBehavior != "kept values" || current.SuggestedOrder[0] != "H1: blocks release" {
		t.Errorf("current %+v", current)
	}
	var missing ReviewResponse
	if err := json.Unmarshal([]byte(`{"summary":"s","findings":[{"severity":"warning","file":"a","title":"t"}],"approval_status":"approved"}`), &missing); err == nil || err.Error() != "missing field `description`" {
		t.Errorf("missing field: %v", err)
	}
}

func TestBuildCodexReviewArgs(t *testing.T) {
	args := buildCodexReviewArgs("gpt-5.3-codex", true, "/tmp/schema.json", "/tmp/project")
	want := []string{"exec", "--json", "--model", "gpt-5.3-codex", "--sandbox", "read-only", "--output-schema", "/tmp/schema.json",
		"-c", `model_verbosity="low"`, "-c", `service_tier="fast"`, "--cd", "/tmp/project", "-"}
	if !slices.Equal(args, want) {
		t.Errorf("args %q", args)
	}
	args = buildCodexReviewArgs("gpt-5.6-sol", false, "schema.json", "")
	if slices.Contains(args, `service_tier="fast"`) || !slices.Contains(args, "--skip-git-repo-check") || slices.Contains(args, "workspace-write") {
		t.Errorf("args %q", args)
	}
}

func TestReviewExecutionDirectory(t *testing.T) {
	reviewed := t.TempDir()
	if dir, cleanup, err := reviewExecutionDirectory(model.BackendClaude, reviewed); err != nil || dir != reviewed {
		t.Errorf("claude dir %q %v", dir, err)
	} else {
		cleanup()
	}
	for _, b := range []model.Backend{model.BackendPi, model.BackendOpencode, model.BackendKimi, model.BackendGrok} {
		dir, cleanup, err := reviewExecutionDirectory(b, reviewed)
		if err != nil || dir == reviewed {
			t.Fatalf("%s dir %q %v", b, dir, err)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("%s isolated dir not empty: %v %v", b, entries, err)
		}
		cleanup()
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s isolated dir kept", b)
		}
	}
}

func TestValidateReviewResponse(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "one\ntwo\n")
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret"), "s\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
	}
	line := func(n uint32) *uint32 { return &n }
	cases := []struct {
		file string
		line *uint32
		want string
	}{
		{"a.go", line(2), ""},
		{"a.go", line(0), ""},
		{"a.go", nil, ""},
		{"a.go", line(3), "Review finding line 3 is outside a.go (0-2)"},
		{"../x", nil, "Review finding uses an unsafe file path: ../x"},
		{"/etc/passwd", nil, "Review finding uses an unsafe file path: /etc/passwd"},
		{"gone.go", nil, "Review finding references a missing file: gone.go"},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			file string
			line *uint32
			want string
		}{"link", nil, "Review finding is outside the reviewed worktree: link"})
	}
	for _, c := range cases {
		_, err := validateReviewResponse(&ReviewResponse{Findings: []ReviewFinding{{File: c.file, Line: c.line}}}, root)
		if got := ""; err != nil {
			got = err.Error()
			if got != c.want {
				t.Errorf("%s:%v: %q, want %q", c.file, c.line, got, c.want)
			}
		} else if c.want != "" {
			t.Errorf("%s:%v accepted, want %q", c.file, c.line, c.want)
		}
	}
}

// reviewRepo is worktree wt1 on branch feature: one commit ahead of
// origin/main, one modified tracked file and one untracked file.
func reviewRepo(t *testing.T, h harness) string {
	repo, _ := gitRepoWithOrigin(t)
	git(t, repo, "checkout", "-q", "-b", "feature")
	writeFile(t, filepath.Join(repo, "thing.txt"), "thing\n")
	git(t, repo, "add", "-A")
	git(t, repo, "commit", "-q", "-m", "feat: thing")
	writeFile(t, filepath.Join(repo, "README.md"), "hello\nchanged\n")
	writeFile(t, filepath.Join(repo, "new.txt"), "brand new\n")
	h.addWorktree(repo, repo, "feature")
	return repo
}

const reviewReply = `{"summary":"ok","findings":[{"severity":"warning","file":"thing.txt","line":1,"title":"t","description":"d"}],"approval_status":"changes_requested"}`

func TestRunReviewWithAI(t *testing.T) {
	h := newHarness(t)
	repo := reviewRepo(t, h)
	h.writePreferences(`{"magic_prompt_backends":{"code_review_backend":"cursor"}}`)
	shots := setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) { return "Review:\n" + reviewReply, nil })

	got := h.mustCall("run_review_with_ai", map[string]any{"worktreePath": repo, "model": "m", "reasoningEffort": "high"})
	want := `{"summary":"ok","findings":[{"id":null,"severity":"warning","category":null,"confidence":null,"blocking":null,"verified":null,"introduced_by_diff":null,"base_behavior":null,"file":"thing.txt","line":1,"title":"t","description":"d","failure_scenario":null,"suggestion":null}],"approval_status":"changes_requested","release_notes":[],"looked_correct":[],"suggested_order":[]}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	calls := shots()
	if len(calls) != 1 {
		t.Fatalf("calls %d", len(calls))
	}
	req := calls[0].req
	if calls[0].backend != model.BackendCursor || req.Model != "m" || req.Effort != "high" || req.JSONSchema != reviewSchema || req.WorkingDir != repo || req.ExecutionMode != "plan" ||
		req.Claude.Tools == nil || *req.Claude.Tools != "Read,Grep,Glob" || req.Claude.MaxTurns != 50 {
		t.Errorf("request on %s: %+v", calls[0].backend, req)
	}
	for _, s := range []string{"feature → main", "+thing", "feat: thing", "## Uncommitted Changes", "+changed", "### New Untracked Files", "brand new", "Mandatory review policy"} {
		if !strings.Contains(req.Prompt, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}

	// A backend that cannot enforce read-only access reviews in an empty
	// directory; the findings are still checked against the worktree.
	shots = setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) { return reviewReply, nil })
	h.mustCall("run_review_with_ai", map[string]any{"worktreePath": repo, "backend": "pi"})
	if req := shots()[0].req; shots()[0].backend != model.BackendPi || req.WorkingDir == repo || req.WorkingDir == "" || req.Model != "sonnet" {
		t.Errorf("pi request %+v", req)
	}
}

func TestRunReviewWithAIErrors(t *testing.T) {
	h := newHarness(t)
	repo, _ := gitRepoWithOrigin(t)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) { return reviewReply, nil })
	if _, err := h.call("run_review_with_ai", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "Worktree not found: "+repo {
		t.Errorf("unknown worktree: %v", err)
	}
	h.addWorktree(repo, repo, "main")
	if _, err := h.call("run_review_with_ai", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "No changes to review" {
		t.Errorf("no changes: %v", err)
	}
	if _, err := h.call("run_review_with_ai", map[string]any{}); err == nil || err.Error() != "Missing field: worktree_path" {
		t.Errorf("missing arg: %v", err)
	}

	h2 := newHarness(t)
	repo2 := reviewRepo(t, h2)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		return `{"summary":"s","findings":[{"severity":"critical","file":"../../etc/passwd","title":"t","description":"d"}],"approval_status":"approved"}`, nil
	})
	if _, err := h2.call("run_review_with_ai", map[string]any{"worktreePath": repo2}); err == nil || err.Error() != "Review finding uses an unsafe file path: ../../etc/passwd" {
		t.Errorf("unsafe path: %v", err)
	}
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) { return `{"summary":"s"}`, nil })
	if _, err := h2.call("run_review_with_ai", map[string]any{"worktreePath": repo2}); err == nil || err.Error() != "Failed to parse review response: missing field `findings`" {
		t.Errorf("claude parse error: %v", err)
	}
	if _, err := h2.call("run_review_with_ai", map[string]any{"worktreePath": repo2, "backend": "kimi"}); err == nil || err.Error() != "Failed to parse Kimi review: missing field `findings`" {
		t.Errorf("kimi parse error: %v", err)
	}
}

func TestCancelReviewWithAI(t *testing.T) {
	h := newHarness(t)
	repo := reviewRepo(t, h)
	started, release := make(chan struct{}), make(chan struct{})
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		close(started)
		<-release
		// A killed backend process fails.
		return "", errors.New("signal: killed")
	})
	if got := h.mustCall("cancel_review_with_ai", map[string]any{"reviewRunId": "run-x"}); got != "false" {
		t.Errorf("cancel unknown run: %s", got)
	}
	done := make(chan error, 1)
	go func() {
		_, err := h.call("run_review_with_ai", map[string]any{"worktreePath": repo, "reviewRunId": "run-x"})
		done <- err
	}()
	<-started
	if got := h.mustCall("cancel_review_with_ai", map[string]any{"reviewRunId": "run-x"}); got != "true" {
		t.Errorf("cancel: %s", got)
	}
	close(release)
	select {
	case err := <-done:
		if err == nil || err.Error() != "Review cancelled" {
			t.Errorf("result: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("review did not return")
	}
}

// fakeCodex installs a shell script as the Jean-managed Codex CLI. It saves
// its arguments (one per line) and stdin next to the returned directory.
func fakeCodex(t *testing.T, rt *core.Runtime, body string) (logDir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake codex")
	}
	logDir = t.TempDir()
	path := codex.BinaryPath(rt)
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '" + logDir + "/args'; done\ncat > '" + logDir + "/stdin'\n" + body
	writeFile(t, path, script)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return logDir
}

func TestRunReviewWithCodex(t *testing.T) {
	h := newHarness(t)
	repo := reviewRepo(t, h)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		t.Fatal("codex review used the one-shot")
		return "", nil
	})
	event, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"type": "agent_message", "content": []any{map[string]any{"type": "output_text", "text": reviewReply}}}})
	logDir := fakeCodex(t, h.rt, "echo '{\"type\":\"thread.started\"}'\necho '"+string(event)+"'\n")

	got := h.mustCall("run_review_with_ai", map[string]any{"worktreePath": repo, "backend": "codex", "model": "gpt-5.6-sol-fast"})
	if !strings.Contains(got, `"file":"thing.txt"`) {
		t.Fatalf("got %s", got)
	}
	args := readLines(t, filepath.Join(logDir, "args"))
	schemaAt := slices.Index(args, "--output-schema")
	if schemaAt < 0 || !strings.Contains(args[schemaAt+1], "jean-codex-review-schema-") || args[len(args)-1] != "-" ||
		!slices.Contains(args, "read-only") || !slices.Contains(args, `service_tier="fast"`) || args[slices.Index(args, "--cd")+1] != repo ||
		args[slices.Index(args, "--model")+1] != "gpt-5.6-sol" {
		t.Errorf("args %q", args)
	}
	if _, err := os.Stat(args[schemaAt+1]); !os.IsNotExist(err) {
		t.Error("schema file not removed")
	}
	if stdin, _ := os.ReadFile(filepath.Join(logDir, "stdin")); !strings.Contains(string(stdin), "feature → main") {
		t.Errorf("stdin %q", stdin)
	}

	fakeCodex(t, h.rt, "echo boom >&2\nexit 3\n")
	if _, err := h.call("run_review_with_ai", map[string]any{"worktreePath": repo, "backend": "codex"}); err == nil || err.Error() != "Codex CLI failed (exit status: 3): stderr=boom, stdout=" {
		t.Errorf("failure: %v", err)
	}
}

func TestExtractCodexReviewStructuredOutput(t *testing.T) {
	if got, err := extractCodexReviewStructuredOutput(`{"type":"turn.completed","output":{"b":1, "a":2}}`); err != nil || got != `{"a":2,"b":1}` { // keys come out sorted
		t.Errorf("turn output %q %v", got, err)
	}
	if got, err := extractCodexReviewStructuredOutput(`{"type":"item.completed","item":{"type":"agent_message","text":"{\"x\":1}"}}`); err != nil || got != `{"x":1}` {
		t.Errorf("agent text %q %v", got, err)
	}
	if _, err := extractCodexReviewStructuredOutput(`{"type":"item.completed","item":{"type":"agent_message","text":"not json"}}`); err == nil || err.Error() != "No structured output found in Codex response" {
		t.Errorf("none: %v", err)
	}
}
