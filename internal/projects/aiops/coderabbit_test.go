package aiops

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/cli/coderabbit"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

func TestParseCoderabbitReviewOutput(t *testing.T) {
	output := `{"type":"review_context","reviewType":"all"}
{"type":"status","phase":"analyzing","status":"reviewing"}
{"type":"finding","severity":"major","fileName":"src/App.tsx","codegenInstructions":"Fix the null check before accessing value.","suggestions":["if (!value) return null;"]}
{"type":"finding","severity":"trivial","fileName":"README.md","codegenInstructions":"Improve wording.","suggestions":[]}
{"type":"finding","severity":"critical","file":"a.go","description":"\n\nAvoid SQL injection here. More text","suggestions":[{"b":1,"a":"<x>"},null,"two"]}
{"type":"complete"}`
	parsed, err := parseCoderabbitReviewOutput(output)
	if err != nil {
		t.Fatal(err)
	}
	f := parsed.Findings
	if len(f) != 3 || f[0].Severity != "warning" || *f[0].Category != "maintainability" || *f[0].Confidence != "high" || !*f[0].Blocking ||
		!*f[0].IntroducedByDiff || *f[0].FailureScenario != "Fix the null check before accessing value." || *f[0].Suggestion != "if (!value) return null;" ||
		f[0].Title != "Fix the null check before accessing value" {
		t.Errorf("first %+v", f[0])
	}
	if f[1].Severity != "suggestion" || *f[1].Blocking || *f[1].Suggestion != "Improve wording." {
		t.Errorf("second %+v", f[1])
	}
	if f[2].Severity != "critical" || *f[2].Category != "security" || f[2].File != "a.go" || f[2].Title != "Avoid SQL injection here" ||
		*f[2].Suggestion != "{\"a\":\"<x>\",\"b\":1}\n\ntwo" {
		t.Errorf("third %+v / %q", f[2], *f[2].Suggestion)
	}
	if parsed.ApprovalStatus != "changes_requested" || parsed.Summary != "CodeRabbit review completed with 3 finding(s): 1 critical, 1 warning, 1 suggestion." {
		t.Errorf("verdict %q %q", parsed.ApprovalStatus, parsed.Summary)
	}

	clean, _ := parseCoderabbitReviewOutput(`{"type":"complete"}`)
	if clean.ApprovalStatus != "approved" || clean.Summary != "CodeRabbit review completed with no findings." || clean.Findings == nil || clean.ReleaseNotes == nil {
		t.Errorf("clean %+v", clean)
	}
	minor, _ := parseCoderabbitReviewOutput(`{"type":"finding","severity":"info"}`)
	if minor.ApprovalStatus != "needs_discussion" || minor.Findings[0].Title != "CodeRabbit reported a finding" {
		t.Errorf("info only %+v", minor)
	}
	if _, err := parseCoderabbitReviewOutput("{\"type\":\"error\",\"message\":\"a\"}\n{\"type\":\"error\"}"); err == nil || err.Error() != "a; Unknown CodeRabbit error" {
		t.Errorf("errors: %v", err)
	}
}

func TestFormatCoderabbitReviewFailure(t *testing.T) {
	stdout := `{"type":"review_context","reviewType":"all","currentBranch":"api-sensitive-data-scrubber","baseBranch":"v4.x"}
{"type":"status","phase":"connecting","status":"connecting_to_review_service"}
{"type":"error","errorType":"review","message":"Review failed: Too many files!\n\nThis PR contains 182 files, which is 32 over the limit of 150.","recoverable":false,"details":{}}`
	if got := formatCoderabbitReviewFailure("exit status: 1", "[error] stopping cli", stdout); got != "CodeRabbit can review up to 150 files; this PR has 182 (32 over). Split the PR or reduce changed files." {
		t.Errorf("too many files: %q", got)
	}
	if got := formatCoderabbitReviewFailure("exit status: 1", `{"type":"error","message":"Review failed: Authentication required.","recoverable":true}`, `{"type":"status","status":"connecting"}`); got != "Authentication required." {
		t.Errorf("structured stderr: %q", got)
	}
	if got := formatCoderabbitReviewFailure("exit status: 1", "network unavailable", `{"type":"status","status":"setting_up"}`); got != "CodeRabbit CLI failed (exit status: 1): network unavailable" {
		t.Errorf("raw: %q", got)
	}
	if got := formatCoderabbitReviewFailure("exit status: 2", "[error] stopping cli", ""); got != "CodeRabbit CLI failed (exit status: 2)" {
		t.Errorf("empty: %q", got)
	}
	if got := formatCoderabbitReviewFailure("exit status: 1", `[log] {"type":"error","error":"  spaced   out  "}`, ""); got != "spaced out" {
		t.Errorf("prefixed line: %q", got)
	}
}

// fakeCoderabbit installs a shell script as the Jean-managed CodeRabbit CLI
// that logs its arguments one per line to the returned file.
func fakeCoderabbit(t *testing.T, rt *core.Runtime, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake coderabbit")
	}
	logPath := t.TempDir() + "/args"
	path := coderabbit.BinaryPath(rt)
	writeFile(t, path, "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '"+logPath+"'; done\n"+body)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return logPath
}

func TestRunCoderabbitReview(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir()) // no coderabbit on PATH
	if _, err := h.call("run_coderabbit_review", map[string]any{"worktreePath": dir}); err == nil || err.Error() != "CodeRabbit CLI not installed" {
		t.Errorf("not installed: %v", err)
	}
	logPath := fakeCoderabbit(t, h.rt, `echo '{"type":"finding","severity":"minor","fileName":"x.go","codegenInstructions":"Tidy."}'`)
	got := h.mustCall("run_coderabbit_review", map[string]any{"worktreePath": dir, "reviewType": "committed"})
	if !strings.Contains(got, `"approval_status":"changes_requested"`) || !strings.Contains(got, `"file":"x.go"`) {
		t.Errorf("got %s", got)
	}
	if args := readLines(t, logPath); !slices.Equal(args, []string{"review", "--agent", "--dir", dir, "--type", "committed"}) {
		t.Errorf("args %q", args)
	}

	fakeCoderabbit(t, h.rt, "echo 'network down' >&2\nexit 4\n")
	if _, err := h.call("run_coderabbit_review", map[string]any{"worktreePath": dir, "reviewType": " "}); err == nil || err.Error() != "CodeRabbit CLI failed (exit status: 4): network down" {
		t.Errorf("failure: %v", err)
	}
}

func TestCancelCoderabbitReview(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	ready := t.TempDir() + "/ready"
	fakeCoderabbit(t, h.rt, "touch '"+ready+"'\nexec sleep 30\n")
	done := make(chan error, 1)
	go func() {
		_, err := h.call("run_coderabbit_review", map[string]any{"worktreePath": dir, "reviewRunId": "cr-run"})
		done <- err
	}()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("returned early: %v", err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	if got := h.mustCall("cancel_review_with_ai", map[string]any{"reviewRunId": "cr-run"}); got != "true" {
		t.Errorf("cancel %s", got)
	}
	if err := <-done; err == nil || err.Error() != "Review cancelled" {
		t.Errorf("result: %v", err)
	}
}

func TestTriggerCoderabbitPRReview(t *testing.T) {
	h := newHarness(t)
	repo, _ := gitRepoWithOrigin(t)
	h.addWorktree(repo, repo, "main")
	calls := fakeGh(t, h.rt, `case "$1 $2" in
"pr view") echo '{"number":12,"url":"https://github.com/acme/app/pull/12"}' ;;
"pr comment") ;;
*) exit 1 ;;
esac`)
	args := map[string]any{"worktreeId": "wt1", "worktreePath": repo, "prNumber": 12}
	for range 2 {
		got := h.mustCall("trigger_coderabbit_pr_review", args)
		if got != `{"pr_number":12,"pr_url":"https://github.com/acme/app/pull/12","comment_body":"@coderabbitai review"}` {
			t.Fatalf("got %s", got)
		}
	}
	if lines := readLines(t, calls); len(lines) != 4 || lines[0] != "pr view 12 --json number,url" || lines[1] != "pr comment 12 --body @coderabbitai review" {
		t.Errorf("gh calls %q", lines)
	}
	data, _ := projects.LoadProjectsData(h.rt)
	wt := data.FindWorktree("wt1")
	if *wt.PRNumber != 12 || *wt.PRURL != "https://github.com/acme/app/pull/12" || len(wt.Labels) != 1 ||
		wt.Labels[0] != (projects.LabelData{Name: "CodeRabbit review", Color: "#ff6a00"}) {
		t.Errorf("worktree %+v", wt)
	}
	invalidations := 0
	for _, e := range h.eventLog() {
		if e == `cache:invalidate {"keys":["projects"]}` {
			invalidations++
		}
	}
	if invalidations != 2 {
		t.Errorf("invalidations %d in %q", invalidations, h.eventLog())
	}

	if _, err := h.call("trigger_coderabbit_pr_review", map[string]any{"worktreePath": repo}); err == nil || err.Error() != "Open or link a PR in Jean first" {
		t.Errorf("no PR: %v", err)
	}
	if _, err := h.call("trigger_coderabbit_pr_review", map[string]any{}); err == nil || err.Error() != "Missing field: worktree_path" {
		t.Errorf("missing arg: %v", err)
	}
	fakeGh(t, h.rt, `echo 'not found' >&2; exit 1`)
	if _, err := h.call("trigger_coderabbit_pr_review", args); err == nil || err.Error() != "Failed to load PR #12: not found\n" {
		t.Errorf("view failure: %v", err)
	}
}

func TestAppendCoderabbitReviewLabel(t *testing.T) {
	labels := projects.AppendCodeRabbitReviewLabel([]projects.LabelData{{Name: "coderabbit REVIEW", Color: "#000"}})
	if len(labels) != 1 || labels[0].Color != "#000" {
		t.Errorf("dedupe %+v", labels)
	}
	raw, _ := json.Marshal(projects.AppendCodeRabbitReviewLabel(nil))
	if string(raw) != `[{"name":"CodeRabbit review","color":"#ff6a00"}]` {
		t.Errorf("new label %s", raw)
	}
}
