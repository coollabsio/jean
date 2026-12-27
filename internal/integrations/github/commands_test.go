package github

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// End-to-end tests through core.Dispatch: a real local git repository for
// remotes, a fake gh, and a temporary data directory. No network.

type ghCall struct {
	args  []string
	dir   string
	stdin string
}

// fakeGh answers gh invocations with reply(args); other processes (git) run
// for real. It returns the recorded gh calls.
func fakeGh(t *testing.T, reply func(args []string) procOutput) *[]ghCall {
	t.Helper()
	real := runProcess
	var mu sync.Mutex
	calls := &[]ghCall{}
	runProcess = func(cmd *exec.Cmd, stdin string) (procOutput, error) {
		if filepath.Base(cmd.Args[0]) != "gh" {
			return real(cmd, stdin)
		}
		mu.Lock()
		*calls = append(*calls, ghCall{args: cmd.Args[1:], dir: cmd.Dir, stdin: stdin})
		mu.Unlock()
		return reply(cmd.Args[1:]), nil
	}
	t.Cleanup(func() { runProcess = real })
	return calls
}

func ok(stdout string) procOutput     { return procOutput{stdout: stdout, ok: true} }
func failed(stderr string) procOutput { return procOutput{stderr: stderr} }

// gitRepo makes a repository whose remotes are name -> url.
func gitRepo(t *testing.T, remotes ...[2]string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	for _, r := range remotes {
		run("remote", "add", r[0], r[1])
	}
	return dir
}

type harness struct {
	t      *testing.T
	rt     *core.Runtime
	events *[]string
}

func newHarness(t *testing.T) harness {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	events := &[]string{}
	rt.Subscribe(func(event string, payload json.RawMessage) { *events = append(*events, event+" "+string(payload)) })
	return harness{t, rt, events}
}

func (h harness) call(name string, args map[string]any) (json.RawMessage, error) {
	raw, _ := json.Marshal(args)
	return core.Dispatch(context.Background(), h.rt, name, raw)
}

func (h harness) mustCall(name string, args map[string]any) string {
	h.t.Helper()
	out, err := h.call(name, args)
	if err != nil {
		h.t.Fatalf("%s: %v", name, err)
	}
	return string(out)
}

func (h harness) file(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(h.rt.DataDir, "git-context", name))
	return string(b), err == nil
}

const issueDetailJSON = `{"number":7,"title":"Login fails","body":"Steps","state":"OPEN","labels":[],"createdAt":"2026-01-01","author":{"login":"amy"},"url":"https://github.com/acme/app/issues/7","comments":[{"body":"Same here","author":{"login":"bob"},"createdAt":"2026-01-02"}]}`

func TestIssueContextLifecycle(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "git@github.com:acme/app.git"})
	calls := fakeGh(t, func(args []string) procOutput { return ok(issueDetailJSON) })

	got := h.mustCall("load_issue_context", map[string]any{"session_id": "s1", "issueNumber": 7, "projectPath": repo})
	if got != `{"number":7,"title":"Login fails","commentCount":1,"repoOwner":"acme","repoName":"app"}` {
		t.Fatalf("load: %s", got)
	}
	wantArgs := []string{"issue", "view", "7", "--json", "number,title,body,state,labels,createdAt,author,url,comments"}
	if c := (*calls)[0]; !reflect.DeepEqual(c.args, wantArgs) || c.dir != repo {
		t.Fatalf("gh call %+v", c)
	}
	content, exists := h.file("acme-app-issue-7.md")
	want := "# GitHub Issue #7: Login fails\n\n---\n\n## Description\n\nSteps\n\n## Comments\n\n### @bob (2026-01-02)\n\nSame here\n\n---\n\n---\n\n*Investigate this issue and propose a solution.*\n"
	if !exists || content != want {
		t.Fatalf("context file %v:\n%s", exists, content)
	}
	refs, _ := h.file("references.json")
	if !strings.Contains(refs, "\"acme-app-7\": {\n      \"sessions\": [\n        \"s1\"\n      ],\n      \"orphaned_at\": null\n    }") {
		t.Errorf("references.json:\n%s", refs)
	}

	if got := h.mustCall("list_loaded_issue_contexts", map[string]any{"sessionId": "s1"}); got != `[{"number":7,"title":"Login fails","commentCount":1,"repoOwner":"acme","repoName":"app"}]` {
		t.Errorf("list: %s", got)
	}

	// The worktree also references the issue; removing the session's
	// attachment keeps the worktree's fallback and the file.
	h.mustCall("attach_loaded_context_to_session", map[string]any{"sessionId": "wt1", "kind": "issue", "number": 7, "projectPath": repo})
	h.mustCall("remove_issue_context", map[string]any{"sessionId": "s1", "worktreeId": "wt1", "issueNumber": 7, "projectPath": repo})
	if _, exists := h.file("acme-app-issue-7.md"); !exists {
		t.Fatal("file removed while the worktree still uses it")
	}
	h.mustCall("remove_issue_context", map[string]any{"sessionId": "wt1", "issueNumber": 7, "projectPath": repo})
	if _, exists := h.file("acme-app-issue-7.md"); exists {
		t.Error("orphaned file kept")
	}
	if n := countEvents(*h.events, `cache:invalidate {"keys":["contexts"]}`); n != 2 {
		t.Errorf("cache invalidations %d: %v", n, *h.events)
	}
	if _, err := h.call("attach_loaded_context_to_session", map[string]any{"sessionId": "s", "kind": "linear", "number": 1, "projectPath": repo}); err == nil || err.Error() != "Unsupported context kind: linear" {
		t.Errorf("unsupported kind: %v", err)
	}
}

func countEvents(events []string, want string) int {
	n := 0
	for _, e := range events {
		if e == want {
			n++
		}
	}
	return n
}

func TestMissingFieldError(t *testing.T) {
	h := newHarness(t)
	for name, args := range map[string]map[string]any{
		"list_github_issues":    {},
		"add_github_comment":    {"projectPath": "/x", "kind": "issue"},
		"load_pr_context":       {"sessionId": "s", "projectPath": "/x"},
		"get_github_discussion": {"projectPath": "/x", "discussionNumber": nil},
	} {
		_, err := h.call(name, args)
		want := map[string]string{
			"list_github_issues": "Missing field: project_path", "add_github_comment": "Missing field: number",
			"load_pr_context": "Missing field: pr_number", "get_github_discussion": "Missing field: discussion_number",
		}[name]
		if err == nil || err.Error() != want {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestListIssuesAcrossLinkedRemotes(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t,
		[2]string{"upstream", "https://github.com/coollabsio/jean.git"},
		[2]string{"origin", "git@github.com:octocat/jean.git"},
		[2]string{"gl", "https://gitlab.com/octocat/jean.git"},
	)
	calls := fakeGh(t, func(args []string) procOutput {
		if args[0] == "api" {
			if strings.Contains(args[1], "coollabsio") {
				return ok(`{"total_count":250}`)
			}
			return failed("HTTP 403")
		}
		repo := args[len(args)-1]
		return ok(`[{"number":1,"title":"from ` + repo + `","body":null,"state":"OPEN","labels":[],"createdAt":"c","author":{"login":"u"},"url":"https://github.com/` + repo + `/issues/1"}]`)
	})
	got := h.mustCall("list_github_issues", map[string]any{"projectPath": repo, "state": "closed"})
	want := `{"issues":[` +
		`{"number":1,"title":"from octocat/jean","body":null,"state":"OPEN","labels":[],"createdAt":"c","author":{"login":"u"},"repo":"octocat/jean","remote":"origin"},` +
		`{"number":1,"title":"from coollabsio/jean","body":null,"state":"OPEN","labels":[],"createdAt":"c","author":{"login":"u"},"repo":"coollabsio/jean","remote":"upstream"}` +
		`],"totalCount":251}`
	if got != want {
		t.Fatalf("got %s", got)
	}
	var listArgs [][]string
	for _, c := range *calls {
		listArgs = append(listArgs, c.args)
	}
	wantArgs := [][]string{
		{"issue", "list", "--json", issueListJSON, "-L", "1000", "--state", "closed", "--repo", "octocat/jean"},
		{"api", "search/issues?q=repo:octocat/jean+is:issue+state:closed&per_page=1"},
		{"issue", "list", "--json", issueListJSON, "-L", "1000", "--state", "closed", "--repo", "coollabsio/jean"},
		{"api", "search/issues?q=repo:coollabsio/jean+is:issue+state:closed&per_page=1"},
	}
	if !reflect.DeepEqual(listArgs, wantArgs) {
		t.Errorf("gh calls %v", listArgs)
	}
}

func TestCollectLinkedSkipsFailingRemoteButStopsOnAuth(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/a/one"}, [2]string{"fork", "https://github.com/b/two"})
	fakeGh(t, func(args []string) procOutput {
		if slices.Contains(args, "b/two") {
			return failed("HTTP 500")
		}
		return ok(`[]`)
	})
	if got := h.mustCall("search_github_prs", map[string]any{"projectPath": repo, "query": "fix"}); got != `[]` {
		t.Errorf("search: %s", got)
	}
	// One remote succeeds, but an auth failure on another fails the whole call.
	fakeGh(t, func(args []string) procOutput {
		if slices.Contains(args, "b/two") {
			return failed("error: gh auth login required")
		}
		return ok(`[]`)
	})
	if _, err := h.call("list_github_prs", map[string]any{"projectPath": repo}); err == nil || err.Error() != errGhNotAuthenticated {
		t.Errorf("auth: %v", err)
	}
}

func TestListIssuesByNumberSkipsMissing(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/a/one"}, [2]string{"fork", "https://github.com/b/two"})
	fakeGh(t, func(args []string) procOutput {
		if slices.Contains(args, "a/one") {
			return failed("GraphQL: Could not resolve to an issue or pull request with the number of 5.")
		}
		return ok(`{"number":5,"title":"t","body":"b","state":"OPEN","labels":[],"createdAt":"c","author":{"login":"u"},"url":"https://github.com/b/two/issues/5"}`)
	})
	got := h.mustCall("get_github_issue_by_number", map[string]any{"projectPath": repo, "issueNumber": 5})
	if !strings.Contains(got, `"repo":"b/two","remote":"fork"`) {
		t.Errorf("got %s", got)
	}
	fakeGh(t, func(args []string) procOutput { return failed("not found") })
	if got := h.mustCall("list_github_prs_by_number", map[string]any{"projectPath": repo, "prNumber": 5}); got != `[]` {
		t.Errorf("prs: %s", got)
	}
	if _, err := h.call("get_github_pr_by_number", map[string]any{"projectPath": repo, "prNumber": 5}); err == nil || err.Error() != "PR #5 not found" {
		t.Errorf("pr: %v", err)
	}
}

func TestAddCommentSendsBodyOnStdin(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/a/one"})
	calls := fakeGh(t, func(args []string) procOutput { return ok("") })
	if got := h.mustCall("add_github_comment", map[string]any{"projectPath": repo, "kind": "pr", "number": 3, "body": "Looks good", "repo": "b/two"}); got != "null" {
		t.Fatalf("got %s", got)
	}
	c := (*calls)[0]
	if !reflect.DeepEqual(c.args, []string{"pr", "comment", "3", "--body-file", "-", "--repo", "b/two"}) || c.stdin != "Looks good" {
		t.Errorf("call %+v", c)
	}
	for args, want := range map[string]string{
		`{"kind":"commit","number":1,"body":"x"}`: "Cannot comment on item type 'commit'",
		`{"kind":"issue","number":1,"body":"  "}`: "Comment is empty",
	} {
		var m map[string]any
		_ = json.Unmarshal([]byte(args), &m)
		m["projectPath"] = repo
		if _, err := h.call("add_github_comment", m); err == nil || err.Error() != want {
			t.Errorf("%s: %v", args, err)
		}
	}
}

func TestPRContextLifecycleWithDiff(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	fakeGh(t, func(args []string) procOutput {
		if args[1] == "diff" {
			return ok("+added\n")
		}
		return ok(`{"number":9,"title":"Add X","body":null,"state":"OPEN","headRefName":"feat","baseRefName":"main","isDraft":false,"createdAt":"c","author":{"login":"me"},"url":"u","labels":[],"comments":[],"reviews":[{"body":"","state":"APPROVED","author":{"login":"bob"},"submittedAt":null}],"additions":1,"deletions":0,"reviewDecision":"APPROVED","reviewRequests":[],"statusCheckRollup":[]}`)
	})
	got := h.mustCall("load_pr_context", map[string]any{"sessionId": "s1", "prNumber": 9, "projectPath": repo})
	if got != `{"number":9,"title":"Add X","commentCount":0,"reviewCount":1,"repoOwner":"acme","repoName":"app"}` {
		t.Fatalf("load: %s", got)
	}
	content, _ := h.file("acme-app-pr-9.md")
	if !strings.Contains(content, "## Changes (Diff)\n\n```diff\n+added\n```\n\n") || !strings.Contains(content, "*No description provided.*") {
		t.Errorf("content:\n%s", content)
	}
	if got := h.mustCall("list_loaded_pr_contexts", map[string]any{"sessionId": "other", "worktreeId": "s1"}); got != `[{"number":9,"title":"Add X","commentCount":0,"reviewCount":1,"repoOwner":"acme","repoName":"app"}]` {
		t.Errorf("list via worktree fallback: %s", got)
	}
	h.mustCall("remove_pr_context", map[string]any{"sessionId": "s1", "prNumber": 9, "projectPath": repo})
	if _, exists := h.file("acme-app-pr-9.md"); exists {
		t.Error("orphaned PR file kept")
	}
}

func TestSecurityAndAdvisoryContexts(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	calls := fakeGh(t, func(args []string) procOutput {
		if strings.Contains(args[1], "dependabot") {
			return ok(`{"number":4,"state":"open","dependency":{"package":{"name":"lodash","ecosystem":"npm"},"manifest_path":"package.json"},"security_advisory":{"ghsa_id":"GHSA-a","cve_id":"CVE-9","summary":"Proto pollution","description":"D","severity":"high"},"created_at":"c","html_url":"h"}`)
		}
		return ok(`{"ghsa_id":"GHSA-b","cve_id":null,"summary":"Leak","description":"L","severity":"critical","state":"draft","author":null,"created_at":"c","published_at":null,"html_url":"h","vulnerabilities":[]}`)
	})
	if got := h.mustCall("load_security_alert_context", map[string]any{"sessionId": "s1", "alertNumber": 4, "projectPath": repo}); got != `{"number":4,"packageName":"lodash","severity":"high","summary":"Proto pollution","repoOwner":"acme","repoName":"app"}` {
		t.Errorf("load security: %s", got)
	}
	if (*calls)[0].args[1] != "/repos/acme/app/dependabot/alerts/4" {
		t.Errorf("endpoint %v", (*calls)[0].args)
	}
	if got := h.mustCall("list_loaded_security_contexts", map[string]any{"sessionId": "x", "worktreeId": "s1"}); got != `[{"number":4,"packageName":"lodash","severity":"high","summary":"Proto pollution","repoOwner":"acme","repoName":"app"}]` {
		t.Errorf("list security: %s", got)
	}
	if got := h.mustCall("load_advisory_context", map[string]any{"sessionId": "wt", "ghsaId": "GHSA-b", "projectPath": repo}); got != `{"ghsaId":"GHSA-b","severity":"critical","summary":"Leak","repoOwner":"acme","repoName":"app"}` {
		t.Errorf("load advisory: %s", got)
	}
	if got := h.mustCall("list_loaded_advisory_contexts", map[string]any{"sessionId": "s1", "worktreeId": "wt"}); got != `[{"ghsaId":"GHSA-b","severity":"critical","summary":"Leak","repoOwner":"acme","repoName":"app"}]` {
		t.Errorf("list advisory: %s", got)
	}
	// The advisory content is readable through the session or its worktree.
	if _, err := h.call("get_advisory_context_content", map[string]any{"sessionId": "s1", "ghsaId": "GHSA-b", "projectPath": repo, "worktreeId": "wt"}); err != nil {
		t.Errorf("advisory via worktree: %v", err)
	}
	if _, err := h.call("get_advisory_context_content", map[string]any{"sessionId": "s1", "ghsaId": "GHSA-b", "projectPath": repo}); err == nil || err.Error() != "Session does not have advisory GHSA-b loaded" {
		t.Errorf("advisory without worktree: %v", err)
	}

	combined, err := SessionContextContent(h.rt, "s1", "wt", repo)
	if err != nil || !strings.HasPrefix(combined, "### Security Alert #4\n\n# Dependabot Alert #4") || !strings.Contains(combined, "\n\n### Advisory GHSA-b\n\n# Security Advisory GHSA-b: Leak") {
		t.Errorf("session content %v:\n%s", err, combined)
	}
	issues, prs, security, err := SessionContextNumbers(h.rt, "s1", "wt")
	if err != nil || len(issues) != 0 || len(prs) != 0 || !reflect.DeepEqual(security, []uint32{4}) {
		t.Errorf("numbers %v %v %v %v", issues, prs, security, err)
	}
}

func TestDependabotListMapsUnavailableToEmpty(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	calls := fakeGh(t, func(args []string) procOutput { return failed("gh: Dependabot alerts are not available (HTTP 404)") })
	if got := h.mustCall("list_dependabot_alerts", map[string]any{"projectPath": repo}); got != `[]` {
		t.Errorf("got %s", got)
	}
	if (*calls)[0].args[1] != "/repos/acme/app/dependabot/alerts?state=open&per_page=100" {
		t.Errorf("endpoint %v", (*calls)[0].args)
	}
	fakeGh(t, func(args []string) procOutput { return failed("HTTP 403: Resource not accessible") })
	if _, err := h.call("list_repository_advisories", map[string]any{"projectPath": repo, "state": "draft"}); err == nil || err.Error() != "Insufficient permissions to access security advisories." {
		t.Errorf("advisories: %v", err)
	}
}

func TestDiscussionCommandsUseGraphQLVariables(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/o/r.git"})
	calls := fakeGh(t, func(args []string) procOutput {
		return ok(`{"data":{"repository":{"discussion":{"number":42,"title":"How?","body":"b","url":"u","closed":true,"isAnswered":false,"createdAt":"c","updatedAt":"d","author":null,"category":null,"comments":{"totalCount":0,"nodes":[]}}}}}`)
	})
	if got := h.mustCall("load_discussion_context", map[string]any{"sessionId": "s1", "discussionNumber": 42, "projectPath": repo}); got != `{"number":42,"title":"How?","commentCount":0,"repoOwner":"o","repoName":"r"}` {
		t.Fatalf("load: %s", got)
	}
	args := (*calls)[0].args
	if args[0] != "api" || args[1] != "graphql" || args[2] != "-f" || !strings.HasPrefix(args[3], "query=query($owner") ||
		!reflect.DeepEqual(args[4:], []string{"-f", "owner=o", "-f", "name=r", "-F", "number=42"}) {
		t.Errorf("args %q", args)
	}
	paths := DiscussionContextPaths(h.rt, "x", "s1")
	if len(paths) != 1 || filepath.Base(paths[0]) != "o-r-discussion-42.md" {
		t.Errorf("paths %v", paths)
	}
	if got := h.mustCall("get_discussion_context_content", map[string]any{"sessionId": "any", "discussionNumber": 42, "projectPath": repo}); !strings.Contains(got, "**Status:** Closed") {
		t.Errorf("content %s", got)
	}
	if _, err := h.call("list_github_discussions", map[string]any{"projectPath": repo, "state": "weird"}); err == nil || err.Error() != "Invalid discussion state: weird" {
		t.Errorf("state: %v", err)
	}
	fakeGh(t, func(args []string) procOutput {
		return procOutput{stdout: `{"data":null,"errors":[{"message":"Field 'discussion' doesn't exist"}]}`, stderr: "gh: exit 1"}
	})
	if _, err := h.call("get_github_discussion", map[string]any{"projectPath": repo, "discussionNumber": 1}); err == nil || err.Error() != "GitHub GraphQL error: Field 'discussion' doesn't exist" {
		t.Errorf("graphql error: %v", err)
	}
}

func TestReferencesReadLegacyWorktreesAndCleanupOrphans(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.rt.DataDir, "git-context")
	_ = os.MkdirAll(dir, 0o755)
	for _, name := range []string{"a-b-issue-1.md", "a-b-advisory-GHSA-z.md", "a-b-discussion-3.md", "a-b-pr-2.md"} {
		_ = os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644)
	}
	_ = os.WriteFile(filepath.Join(dir, "references.json"), []byte(`{
		"issues":{"a-b-1":{"worktrees":[],"orphaned_at":1}},
		"prs":{"a-b-2":{"sessions":["s"],"orphaned_at":null}},
		"advisories":{"a-b::GHSA-z":{"sessions":[],"orphaned_at":1}},
		"discussions":{"a-b-3":{"sessions":[],"orphaned_at":1}},
		"linear":{"P-ENG-1":{"worktrees":["w"],"orphaned_at":null}}}`), 0o644)

	keys, err := SessionRefs(h.rt, RefLinear, "w")
	if err != nil || !reflect.DeepEqual(keys, []string{"P-ENG-1"}) {
		t.Fatalf("legacy alias: %v %v", keys, err)
	}
	deleted, err := CleanupOrphanedContexts(h.rt, 7)
	if err != nil || deleted != 3 {
		t.Fatalf("deleted %d %v", deleted, err)
	}
	if _, exists := h.file("a-b-pr-2.md"); !exists {
		t.Error("referenced PR deleted")
	}
	refs, _ := LoadContextReferences(h.rt)
	if len(refs.Issues) != 0 || len(refs.PRs) != 1 || len(refs.Linear) != 1 {
		t.Errorf("refs %+v", refs)
	}

	orphaned, err := RemoveAllSessionReferences(h.rt, "s")
	if err != nil || !reflect.DeepEqual(orphaned.PRs, []string{"a-b-2"}) {
		t.Errorf("orphaned %+v %v", orphaned, err)
	}
	raw, _ := h.file("references.json")
	if !strings.Contains(raw, `"sentry": {}`) || !strings.Contains(raw, `"plane": {}`) {
		t.Errorf("empty maps not written as {}:\n%s", raw)
	}
}

func TestContextLinkUsageCommand(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	if err := AddReference(h.rt, RefIssues, NumberedKey("acme-app", 3), "s1"); err != nil {
		t.Fatal(err)
	}
	got := h.mustCall("get_context_link_usage", map[string]any{"project_path": repo})
	if got != `{"issues":{"3":["s1"]},"prs":{},"security":{},"advisories":{},"linear":{},"discussions":{}}` {
		t.Errorf("got %s", got)
	}
}

func TestWorkflowRunsCommand(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	calls := fakeGh(t, func(args []string) procOutput {
		return ok(`[{"databaseId":2,"name":"b","displayTitle":"t","status":"completed","conclusion":"failure","event":"push","headBranch":"main","createdAt":"c","url":"u","workflowName":"CI"}]`)
	})
	got := h.mustCall("list_workflow_runs", map[string]any{"projectPath": repo, "branch": "main"})
	if !strings.HasSuffix(got, `"failedCount":1}`) {
		t.Errorf("got %s", got)
	}
	if args := (*calls)[0].args; !reflect.DeepEqual(args[len(args)-4:], []string{"-L", "100", "--branch", "main"}) {
		t.Errorf("args %v", args)
	}
}

func TestWorkflowRunActionCommands(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	result := ok("")
	calls := fakeGh(t, func(args []string) procOutput { return result })

	// Run IDs are larger than 32 bits.
	h.mustCall("cancel_workflow_run", map[string]any{"projectPath": repo, "runId": 20512345678})
	h.mustCall("rerun_workflow_run", map[string]any{"projectPath": repo, "runId": 20512345678})
	h.mustCall("rerun_workflow_run", map[string]any{"projectPath": repo, "runId": 20512345678, "failedOnly": true})
	want := [][]string{
		{"run", "cancel", "20512345678"},
		{"run", "rerun", "20512345678"},
		{"run", "rerun", "20512345678", "--failed"},
	}
	for i, args := range want {
		if got := (*calls)[i].args; !reflect.DeepEqual(got[len(got)-len(args):], args) {
			t.Errorf("call %d: args %v, want %v", i, got, args)
		}
	}

	result = failed("Cannot cancel a workflow run that is completed\n")
	if err := CancelWorkflowRun(h.rt, repo, 1); err == nil || err.Error() != "gh run cancel failed: Cannot cancel a workflow run that is completed" {
		t.Errorf("cancel error: %v", err)
	}
}

// fakeForge serves GitLab projects and records what was delegated.
type fakeForge struct {
	Forge
	calls []string
}

func (f *fakeForge) Provider() projects.GitProvider { return projects.ProviderGitLab }
func (f *fakeForge) ListIssues(_ context.Context, _ *core.Runtime, _ string, state *string) (IssueListResult, error) {
	f.calls = append(f.calls, "ListIssues "+deref(state))
	return IssueListResult{Issues: []Issue{}}, nil
}
func (f *fakeForge) GetPRStatus(context.Context, *core.Runtime, string, uint32) (ForgePRStatus, error) {
	return ForgePRStatus{State: PRStateOpen, CheckStatus: ptr(CheckPending), Mergeable: ptr(Mergeable), BaseBranch: "develop"}, nil
}

func TestForgeProjectsDelegate(t *testing.T) {
	h := newHarness(t)
	fake := &fakeForge{}
	SetForge(projects.ProviderGitLab, fake)
	t.Cleanup(func() { SetForge(projects.ProviderGitLab, nil) })
	repo := gitRepo(t, [2]string{"origin", "git@git.example.com:team/app.git"})
	if err := os.WriteFile(filepath.Join(repo, "jean.json"), []byte(`{"provider":{"git":"gitlab"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := fakeGh(t, func(args []string) procOutput { return failed("must not run gh") })

	h.mustCall("list_github_issues", map[string]any{"projectPath": repo, "state": "all"})
	if !reflect.DeepEqual(fake.calls, []string{"ListIssues all"}) {
		t.Errorf("delegated %v", fake.calls)
	}
	for name, want := range map[string]string{
		"list_dependabot_alerts":     `[]`,
		"list_repository_advisories": `[]`,
		"list_workflow_runs":         `{"runs":[],"failedCount":0}`,
		"list_github_discussions":    `{"discussions":[],"totalCount":0,"endCursor":null,"hasNextPage":false}`,
	} {
		if got := h.mustCall(name, map[string]any{"projectPath": repo}); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
	if _, err := GetDependabotAlert(h.rt, repo, 1); err == nil || err.Error() != "Security alerts are not available for GitLab projects." {
		t.Errorf("dependabot alert: %v", err)
	}
	// A self-hosted forge counts as a forge, so the repository key resolves.
	if id, err := RepoIdentifierFor(repo); err != nil || id.Key() != "team-app" {
		t.Errorf("identifier %v %v", id, err)
	}
	status, err := GetPRStatus(h.rt, repo, 4, "https://git.example.com/team/app/-/merge_requests/4", "wt")
	if err != nil || status.BaseBranch != "develop" || *status.CheckStatus != CheckPending || *status.Mergeable != Mergeable || status.ReviewDecision != nil || status.DisplayStatus != DisplayOpen || status.PRNumber != 4 || status.WorktreeID != "wt" {
		t.Errorf("forge status %+v %v", status, err)
	}
	if len(*calls) != 0 {
		t.Errorf("gh ran for a GitLab project: %v", *calls)
	}
}

func TestGitHubPRStatusUsesRESTWithETags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script fake gh")
	}
	h := newHarness(t)
	repo := gitRepo(t, [2]string{"origin", "https://github.com/acme/app.git"})
	// The REST calls run the resolved gh for real, so fake the managed binary.
	ghPath := gh.ManagedBinaryPath(h.rt)
	callLog := filepath.Join(t.TempDir(), "calls.log")
	writeGh := func(body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(ghPath), 0o755); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + callLog + "'\nfor last; do :; done\n" + body
		if err := os.WriteFile(ghPath, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	calls := func() []string {
		t.Helper()
		data, _ := os.ReadFile(callLog)
		_ = os.Remove(callLog)
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	writeGh(`case "$last" in
'repos/acme/app/pulls/5') body='{"state":"open","merged":false,"draft":false,"mergeable":false,"requested_reviewers":[{}],"requested_teams":[],"base":{"ref":"main"},"head":{"sha":"abc"}}' ;;
'repos/acme/app/pulls/5/reviews?per_page=100') body='[]' ;;
'repos/acme/app/commits/abc/check-runs?per_page=100') body='{"check_runs":[{"status":"in_progress","conclusion":null}]}' ;;
'repos/acme/app/commits/abc/status') body='{"statuses":[{"state":"success"}]}' ;;
esac
printf 'HTTP/2.0 200 OK\r\nEtag: "e-%s"\r\n\r\n%s' "$last" "$body"
`)
	status, err := GetPRStatus(h.rt, repo, 5, "https://github.com/acme/app/pull/5", "wt")
	if err != nil {
		t.Fatal(err)
	}
	got := mustJSON(t, status)
	for _, want := range []string{`"state":"open"`, `"review_decision":"review_required"`, `"check_status":"pending"`, `"display_status":"review"`, `"mergeable":"conflicting"`, `"base_branch":"main"`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing %s", got, want)
		}
	}
	if first := calls()[0]; first != "api -i repos/acme/app/pulls/5" {
		t.Errorf("first call %q", first)
	}
	// The second poll revalidates everything but the PR itself.
	if _, err := GetPRStatus(h.rt, repo, 5, "https://github.com/acme/app/pull/5", "wt"); err != nil {
		t.Fatal(err)
	}
	second := calls()
	if strings.Contains(second[0], "-H") {
		t.Errorf("PR fetched with ETag: %q", second[0])
	}
	if !strings.Contains(second[1], `If-None-Match: "e-repos/acme/app/pulls/5/reviews?per_page=100"`) {
		t.Errorf("reviews not revalidated: %q", second[1])
	}

	writeGh(`printf 'HTTP/2.0 404 Not Found\r\n\r\n{}'
echo "gh: Not Found (HTTP 404)" >&2
exit 1
`)
	if _, err := GetPRStatus(h.rt, repo, 6, "https://github.com/acme/app/pull/6", "wt"); err == nil || err.Error() != "PR not found - may have been deleted" {
		t.Errorf("404: %v", err)
	}
}

func TestListOpenIssuesReadsEveryPageAndTheAuthorRole(t *testing.T) {
	h := newHarness(t)
	fakeGh(t, func(args []string) procOutput {
		if slices.Contains(args, "cursor=c1") {
			return ok(`{"data":{"repository":{"issues":{"nodes":[{"number":1,"authorAssociation":"MEMBER","labels":{"nodes":[]}}],"pageInfo":{"hasNextPage":false,"endCursor":"c2"}}}}}`)
		}
		return ok(`{"data":{"repository":{"issues":{"nodes":[{"number":2,"authorAssociation":"CONTRIBUTOR","labels":{"nodes":[{"name":"bug"}]}}],"pageInfo":{"hasNextPage":true,"endCursor":"c1"}}}}}`)
	})
	got, err := ListOpenIssues(h.rt, t.TempDir())
	want := []OpenIssue{{Number: 2, Labels: []string{"bug"}}, {Number: 1, Labels: []string{}, TrustedAuthor: true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v (%v)", got, err)
	}
}

// A label is an approval only when another person added it to the text as it is
// now.
func TestLabelConfirmsOnlyTheCurrentText(t *testing.T) {
	label := func(actor, at string) string {
		return `{"__typename":"LabeledEvent","createdAt":"` + at + `","actor":` + actor + `,"label":{"name":"bug"}}`
	}
	const (
		maintainer = `{"__typename":"User","login":"m"}`
		author     = `{"__typename":"User","login":"a"}`
		bot        = `{"__typename":"Bot","login":"triage"}`
		t1         = "2026-01-01T00:00:00Z"
		t2         = "2026-01-02T00:00:00Z"
	)
	rename := func(actor, at string) string {
		return `{"__typename":"RenamedTitleEvent","createdAt":"` + at + `","actor":` + actor + `}`
	}
	edit := func(editor, at string) string { return `"editor":` + editor + `,"lastEditedAt":"` + at + `",` }
	for name, c := range map[string]struct {
		edit, events string
		want         bool
	}{
		"maintainer":                      {"", label(maintainer, t1), true},
		"author":                          {"", label(author, t1), false},
		"bot":                             {"", label(bot, t1), false},
		"deleted account":                 {"", label("null", t1), false},
		"no event (issue template)":       {"", "", false},
		"author edits after the label":    {edit(author, t2), label(maintainer, t1), false},
		"author edits at the same time":   {edit(author, t1), label(maintainer, t1), false},
		"unknown editor after the label":  {edit("null", t2), label(maintainer, t1), false},
		"maintainer edits after":          {edit(maintainer, t2), label(maintainer, t1), true},
		"label added again after an edit": {edit(author, t1), label(maintainer, t1) + "," + label(maintainer, t2), true},
		"author renames after the label":  {"", label(maintainer, t1) + "," + rename(author, t2), false},
		"maintainer renames after":        {"", label(maintainer, t1) + "," + rename(maintainer, t2), true},
		"bot adds a removed label again":  {"", label(maintainer, t1) + "," + label(bot, t2), false},
	} {
		h := newHarness(t)
		fakeGh(t, func(args []string) procOutput {
			if !slices.Contains(args, "number=4") {
				t.Errorf("args %v", args)
			}
			return ok(`{"data":{"repository":{"issue":{"number":4,"state":"OPEN","authorAssociation":"NONE","author":{"__typename":"User","login":"a"},` + c.edit +
				`"labels":{"nodes":[{"name":"bug"}]},"closedByPullRequestsReferences":{"nodes":[{"state":"OPEN"}]},"timelineItems":{"nodes":[` + c.events + `]}}}}}`)
		})
		got, err := GetOpenIssue(h.rt, t.TempDir(), 4)
		if err != nil || got == nil || !got.HasOpenPR {
			t.Fatalf("%s: %+v (%v)", name, got, err)
		}
		if confirmed := slices.Contains(got.ConfirmedLabels, "bug"); confirmed != c.want {
			t.Errorf("%s: confirmed %v", name, confirmed)
		}
	}
}

func TestGetOpenIssueIsNilForAClosedIssue(t *testing.T) {
	h := newHarness(t)
	fakeGh(t, func([]string) procOutput {
		return ok(`{"data":{"repository":{"issue":{"number":4,"state":"CLOSED"}}}}`)
	})
	if got, err := GetOpenIssue(h.rt, t.TempDir(), 4); err != nil || got != nil {
		t.Fatalf("got %+v (%v)", got, err)
	}
}
