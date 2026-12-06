package projects

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

// gopGlobalGitConfig points git's global config at a fresh temp file.
func gopGlobalGitConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".gitconfig")
	t.Setenv("GIT_CONFIG_GLOBAL", path)
	return path
}

func TestGitIdentity(t *testing.T) {
	gopGlobalGitConfig(t)
	h := newHarness(t)
	if got := h.mustCall("check_git_identity", `{}`); got != `{"name":null,"email":null}` {
		t.Fatalf("got %s", got)
	}
	h.mustCall("set_git_identity", `{"name":"Ada Lovelace","email":"ada@example.com"}`)
	if got := h.mustCall("check_git_identity", `null`); got != `{"name":"Ada Lovelace","email":"ada@example.com"}` {
		t.Fatalf("got %s", got)
	}
	if _, err := h.call("set_git_identity", `{"name":"x"}`); err == nil || err.Error() != "Missing field: email" {
		t.Fatalf("got %v", err)
	}
}

func TestCloneProject(t *testing.T) {
	root := t.TempDir()
	upstream := initRepo(t, filepath.Join(root, "upstream"))
	// Route the https URL to the local repo so the test needs no network.
	config := gopGlobalGitConfig(t)
	gitT(t, root, "config", "--file", config, "url."+upstream+".insteadOf", "https://example.invalid/acme/api.git")

	h := newHarness(t)
	dest := filepath.Join(root, "nested", "api")
	got := decode[Project](t, h.mustCall("clone_project", argsJSON(t, map[string]any{
		"url": " https://example.invalid/acme/api.git ", "path": dest, "parentId": "folder",
	})))
	if got.Name != "api" || got.Path != dest || got.DefaultBranch != "main" || deref(got.ParentID) != "folder" || got.ID == "" {
		t.Fatalf("got %+v", got)
	}
	if !platform.Exists(filepath.Join(dest, "README")) {
		t.Fatal("repo is cloned")
	}
	if data := h.load(); len(data.Projects) != 1 || data.Projects[0].ID != got.ID {
		t.Fatalf("stored %+v", data.Projects)
	}
	if ev := h.takeEvents(); !slices.Equal(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}

	for args, want := range map[string]string{
		`{"url":"ftp://x/y","path":"/tmp/x"}`:                                              "Invalid git URL. Use HTTPS (https://...) or SSH (git@...) format.",
		argsJSON(t, map[string]string{"url": "git@example.invalid:a/b.git", "path": dest}): "Destination already exists: " + dest,
		`{"url":"https://x"}`: "Missing field: path",
	} {
		if _, err := h.call("clone_project", args); err == nil || err.Error() != want {
			t.Errorf("%s: got %v, want %q", args, err, want)
		}
	}
}

func TestRemoveGitRemote(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gitT(t, repo, "remote", "add", "fork", "https://example.invalid/fork.git")
	h := newHarness(t)
	if got := h.mustCall("remove_git_remote", argsJSON(t, map[string]string{"repoPath": repo, "remoteName": "fork"})); got != "null" {
		t.Fatalf("got %s", got)
	}
	if remoteExists(repo, "fork") {
		t.Fatal("remote is removed")
	}
	_, err := h.call("remove_git_remote", argsJSON(t, map[string]string{"repoPath": repo, "remoteName": "fork"}))
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to remove remote: ") {
		t.Fatalf("got %v", err)
	}
}

func TestRevertFile(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	gopCommit(t, repo, "old.txt", "old\n")
	h := newHarness(t)
	revert := func(file, status string) error {
		_, err := h.call("revert_file", argsJSON(t, map[string]string{"worktreePath": repo, "filePath": file, "fileStatus": status}))
		return err
	}

	gopWrite(t, repo, "README", "changed\n")
	os.Remove(filepath.Join(repo, "old.txt"))
	if err := revert("README", "modified"); err != nil {
		t.Fatal(err)
	}
	if err := revert("old.txt", "deleted"); err != nil {
		t.Fatal(err)
	}

	gopWrite(t, repo, "new.txt", "new\n")
	gitT(t, repo, "add", "new.txt")
	if err := revert("new.txt", "added"); err != nil {
		t.Fatal(err)
	}

	gitT(t, repo, "mv", "old.txt", "renamed.txt")
	if err := revert("renamed.txt", "renamed"); err != nil {
		t.Fatal(err)
	}
	gitT(t, repo, "checkout", "HEAD", "--", "old.txt") // the old path comes back via a checkout
	if status := gitT(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree is clean after reverts, got %q", status)
	}

	if err := revert("x", "copied"); err == nil || err.Error() != "Unknown file status: copied" {
		t.Fatalf("got %v", err)
	}
	if err := revert("missing.txt", "modified"); err == nil || !strings.HasPrefix(err.Error(), "Failed to revert file: ") {
		t.Fatalf("got %v", err)
	}
}

func TestSetWorktreeLastOpened(t *testing.T) {
	h := newHarness(t)
	seedWorktrees(h, t.TempDir())
	if got := h.mustCall("set_worktree_last_opened", `{"worktreeId":"w1"}`); got != "null" {
		t.Fatalf("got %s", got)
	}
	if at := h.load().FindWorktree("w1").LastOpenedAt; at == nil || *at == 0 {
		t.Fatal("last_opened_at is set")
	}
	if len(h.takeEvents()) != 0 {
		t.Fatal("Rust emits nothing")
	}
	if _, err := h.call("set_worktree_last_opened", `{"worktreeId":"zz"}`); err == nil || err.Error() != "Worktree not found: zz" {
		t.Fatalf("got %v", err)
	}
}

func TestGitStashAndPop(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	h := newHarness(t)
	args := argsJSON(t, map[string]string{"worktreePath": repo})
	gopWrite(t, repo, "untracked.txt", "u\n")
	if got := decode[string](t, h.mustCall("git_stash", args)); !strings.HasPrefix(got, "Saved working directory") {
		t.Fatalf("got %q", got)
	}
	if hasUncommittedChanges(repo) {
		t.Fatal("untracked files are stashed too")
	}
	h.mustCall("git_stash_pop", args)
	if !platform.Exists(filepath.Join(repo, "untracked.txt")) {
		t.Fatal("pop restores the file")
	}
	if _, err := h.call("git_stash_pop", args); err == nil || !strings.Contains(err.Error(), "No stash entries found") {
		t.Fatalf("got %v", err)
	}
}

// Ported from the Rust parse_command_content tests.
func TestParseCommandContent(t *testing.T) {
	body, description, tools := parseCommandContent("---\nallowed-tools: [Read, \"Bash(git status:*)\"]\ndescription: Test command\n---\n\nBody\n")
	if strings.TrimSpace(body) != "Body" || deref(description) != "Test command" || !slices.Equal(tools, []string{"Read", "Bash(git status:*)"}) {
		t.Fatalf("list: %q %v %v", body, description, tools)
	}
	_, description, tools = parseCommandContent("---\nallowed-tools: Bash(git add:*), Bash(git status:*), Bash(git commit:*), Bash(git push:*)\ndescription: Test command\n---\n\nBody\n")
	if deref(description) != "Test command" || !slices.Equal(tools, []string{"Bash(git add:*)", "Bash(git status:*)", "Bash(git commit:*)", "Bash(git push:*)"}) {
		t.Fatalf("string: %v %v", description, tools)
	}
	_, _, tools = parseCommandContent("---\nallowed-tools: Read, , Bash(git status:*),   \n---\n\nBody\n")
	if !slices.Equal(tools, []string{"Read", "Bash(git status:*)"}) {
		t.Fatalf("empty entries: %v", tools)
	}
	body, description, tools = parseCommandContent("# Heading\nno frontmatter")
	if body != "# Heading\nno frontmatter" || deref(description) != "Heading" || tools == nil || len(tools) != 0 {
		t.Fatalf("fallback: %q %v %v", body, description, tools)
	}
	body, description, _ = parseCommandContent("---\n: [bad\n---\n# Title\nBody")
	if body != "# Title\nBody" || deref(description) != "Title" {
		t.Fatalf("bad yaml: %q %v", body, description)
	}
}

func TestResolveClaudeCommand(t *testing.T) {
	dir := t.TempDir()
	gopWrite(t, dir, "marker.txt", "")
	gopWrite(t, dir, "cmd.md", "---\ndescription: Status\nallowed-tools: Bash\n---\nFiles: !`ls marker.txt` / !`exit 3` / !`echo oops >&2; false`\n")
	h := newHarness(t)
	got := h.mustCall("resolve_claude_command", argsJSON(t, map[string]string{"commandPath": filepath.Join(dir, "cmd.md"), "workingDir": dir}))
	resolved := decode[ResolvedCommand](t, got)
	wantContent := "Files: marker.txt\n / [command failed: `exit 3` failed: exit status 3] / [command failed: `echo oops >&2; false` failed: oops]\n"
	if resolved.Content != wantContent || deref(resolved.Description) != "Status" || !slices.Equal(resolved.AllowedTools, []string{"Bash"}) {
		t.Fatalf("got %s", got)
	}
	_, err := h.call("resolve_claude_command", argsJSON(t, map[string]string{"commandPath": "x", "workingDir": filepath.Join(dir, "nope")}))
	if err == nil || err.Error() != "Working directory does not exist: "+filepath.Join(dir, "nope") {
		t.Fatalf("got %v", err)
	}
	_, err = h.call("resolve_claude_command", argsJSON(t, map[string]string{"commandPath": filepath.Join(dir, "nope.md"), "workingDir": dir}))
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to read command file: ") {
		t.Fatalf("got %v", err)
	}
}

func TestJeanConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t)
	args := argsJSON(t, map[string]string{"projectPath": dir})
	if got := h.mustCall("get_jean_config", args); got != "null" {
		t.Fatalf("absent jean.json is null, got %s", got)
	}
	h.mustCall("save_jean_config", `{"projectPath":`+argsJSON(t, dir)+`,"config":{"scripts":{"setup":"bun i","run":["a","b"]}}}`)
	raw, err := os.ReadFile(filepath.Join(dir, "jean.json"))
	if err != nil {
		t.Fatal(err)
	}
	wantFile := "{\n  \"scripts\": {\n    \"setup\": \"bun i\",\n    \"teardown\": null,\n    \"run\": [\n      \"a\",\n      \"b\"\n    ]\n  }\n}\n"
	if string(raw) != wantFile {
		t.Fatalf("file %q", raw)
	}
	if got := h.mustCall("get_jean_config", args); got != `{"scripts":{"setup":"bun i","teardown":null,"run":["a","b"]}}` {
		t.Fatalf("got %s", got)
	}
	gopWrite(t, dir, "jean.json", "{not json")
	if got := h.mustCall("get_jean_config", args); got != "null" {
		t.Fatalf("unparsable jean.json is null, got %s", got)
	}
	if _, err := h.call("save_jean_config", args); err == nil || err.Error() != "Missing field: config" {
		t.Fatalf("got %v", err)
	}
}
