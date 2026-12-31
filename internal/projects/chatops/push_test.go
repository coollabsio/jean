package chatops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/projects"
)

// forkWebURL is the fork's clone URL; the tests rewrite it to a local path.
const forkWebURL = "https://forge.example/contrib/app.git"

// pushFakeForge serves only the PR head lookup that prGitPushToPR uses.
type pushFakeForge struct {
	github.Forge
	provider projects.GitProvider
	head     github.PRHead
	err      error
}

func (f *pushFakeForge) Provider() projects.GitProvider { return f.provider }

func (f *pushFakeForge) GetPRHead(_ context.Context, _ *core.Runtime, _ string, _ uint32) (github.PRHead, error) {
	return f.head, f.err
}

func withPushFakeForge(t *testing.T, provider projects.GitProvider, head github.PRHead, err error) {
	t.Helper()
	github.SetForge(provider, &pushFakeForge{provider: provider, head: head, err: err})
	t.Cleanup(func() { github.SetForge(provider, nil) })
}

func writeProviderConfig(t *testing.T, repo string, provider projects.GitProvider) {
	t.Helper()
	writeFile(t, filepath.Join(repo, "jean.json"), fmt.Sprintf(`{"provider":{"git":%q}}`, provider))
}

func TestPRGitPushToSameRepoPRHeadOffGitHub(t *testing.T) {
	for _, provider := range []projects.GitProvider{projects.ProviderGitLab, projects.ProviderGitea} {
		t.Run(string(provider), func(t *testing.T) {
			withPushFakeForge(t, provider, github.PRHead{Branch: "pr-head"}, nil)
			h := newHarness(t)
			r := newPRRepos(t)
			gitT(t, r.clone, "checkout", "-q", "-b", "local-name")
			commitFile(t, r.clone, "a.txt", "a\n")
			writeProviderConfig(t, r.clone, provider)
			h.savePRWorktree(r.clone, func(w *projects.Worktree) {
				w.PRNumber, w.PRURL = core.Ptr(uint32(7)), core.Ptr("https://forge.example/acme/app/pull/7")
			})

			got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":7}`, r.clone)))
			if got.FellBack || got.PermissionDenied {
				t.Fatalf("response %+v", got)
			}
			if gitT(t, r.origin, "rev-parse", "pr-head") != gitT(t, r.clone, "rev-parse", "HEAD") {
				t.Fatal("origin pr-head is not HEAD")
			}
			if wt := h.load().FindWorktree("wt1"); deref(wt.PRPushRemote) != "origin" || deref(wt.PRPushBranch) != "pr-head" {
				t.Fatalf("push target %v/%v", wt.PRPushRemote, wt.PRPushBranch)
			}
		})
	}
}

func TestPRGitPushToForkPRUsesForkRemoteOffGitHub(t *testing.T) {
	for _, provider := range []projects.GitProvider{projects.ProviderGitLab, projects.ProviderGitea} {
		t.Run(string(provider), func(t *testing.T) {
			h := newHarness(t)
			r := newPRRepos(t)
			fork := filepath.Join(r.root, "contrib", "app.git")
			if err := os.MkdirAll(filepath.Dir(fork), 0o755); err != nil {
				t.Fatal(err)
			}
			gitT(t, r.root, "clone", "-q", "--bare", r.origin, fork)
			gitT(t, r.clone, "config", "url."+fork+".insteadOf", forkWebURL)
			gitT(t, fork, "branch", "fix", "main")
			gitT(t, r.clone, "checkout", "-q", "-b", "pr-5")
			commitFile(t, r.clone, "b.txt", "b\n")
			writeProviderConfig(t, r.clone, provider)
			withPushFakeForge(t, provider, github.PRHead{
				Branch: "fix", IsFork: true, Owner: "contrib", Repo: "app",
				HTTPSURL: forkWebURL,
			}, nil)
			h.savePRWorktree(r.clone, nil)

			got := decode[prGitPushResponse](t, h.mustCall("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":5}`, r.clone)))
			if got.FellBack || got.PermissionDenied {
				t.Fatalf("response %+v", got)
			}
			if gitT(t, fork, "rev-parse", "fix") != gitT(t, r.clone, "rev-parse", "HEAD") {
				t.Fatal("fork fix is not HEAD")
			}
			if gitT(t, r.origin, "branch", "--list", "fix") != "" {
				t.Fatal("fork branch was pushed to origin")
			}
			if url := gitT(t, r.clone, "remote", "get-url", "contrib"); url != fork {
				t.Fatalf("fork remote url %q, want %q", url, fork)
			}
			if wt := h.load().FindWorktree("wt1"); deref(wt.PRPushRemote) != "contrib" || deref(wt.PRPushBranch) != "fix" {
				t.Fatalf("push target %v/%v", wt.PRPushRemote, wt.PRPushBranch)
			}
		})
	}
}

func TestPRGitPushToUnwritableForkFailsWithoutOriginFallback(t *testing.T) {
	for _, provider := range []projects.GitProvider{projects.ProviderGitLab, projects.ProviderGitea} {
		t.Run(string(provider), func(t *testing.T) {
			h := newHarness(t)
			r := newPRRepos(t)
			fork := filepath.Join(r.root, "contrib", "app.git")
			if err := os.MkdirAll(filepath.Dir(fork), 0o755); err != nil {
				t.Fatal(err)
			}
			gitT(t, r.root, "clone", "-q", "--bare", r.origin, fork)
			gitT(t, r.clone, "config", "url."+fork+".insteadOf", forkWebURL)
			hook := filepath.Join(fork, "hooks", "pre-receive")
			writeFile(t, hook, "#!/bin/sh\necho 'permission denied' >&2\nexit 1\n")
			if err := os.Chmod(hook, 0o755); err != nil {
				t.Fatal(err)
			}
			gitT(t, r.clone, "checkout", "-q", "-b", "pr-5")
			commitFile(t, r.clone, "b.txt", "b\n")
			writeProviderConfig(t, r.clone, provider)
			withPushFakeForge(t, provider, github.PRHead{
				Branch: "fix", IsFork: true, Owner: "contrib", Repo: "app",
				HTTPSURL: forkWebURL,
			}, nil)
			h.savePRWorktree(r.clone, nil)
			before := gitT(t, r.origin, "rev-parse", "main")

			_, err := h.call("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":5}`, r.clone))
			if err == nil || !strings.Contains(err.Error(), "Permission denied pushing to fork") {
				t.Fatalf("err = %v", err)
			}
			if gitT(t, r.origin, "rev-parse", "main") != before {
				t.Fatal("origin main moved")
			}
			if gitT(t, r.origin, "branch", "--list", "fix") != "" || gitT(t, r.origin, "branch", "--list", "pr-5") != "" {
				t.Fatal("failed fork push fell back to origin")
			}
		})
	}
}

func TestPRGitPushToDeletedForkReturnsLookupError(t *testing.T) {
	for _, provider := range []projects.GitProvider{projects.ProviderGitLab, projects.ProviderGitea} {
		t.Run(string(provider), func(t *testing.T) {
			h := newHarness(t)
			r := newPRRepos(t)
			gitT(t, r.clone, "checkout", "-q", "-b", "pr-5")
			commitFile(t, r.clone, "b.txt", "b\n")
			writeProviderConfig(t, r.clone, provider)
			withPushFakeForge(t, provider, github.PRHead{}, errors.New("Fork repository for PR #5 is not available (it may have been deleted)"))
			h.savePRWorktree(r.clone, nil)
			before := gitT(t, r.origin, "rev-parse", "main")

			_, err := h.call("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":5}`, r.clone))
			if err == nil || !strings.Contains(err.Error(), "not available") {
				t.Fatalf("err = %v", err)
			}
			if gitT(t, r.origin, "rev-parse", "main") != before {
				t.Fatal("origin main moved")
			}
			if gitT(t, r.origin, "branch", "--list", "pr-5") != "" {
				t.Fatal("deleted fork push fell back to origin")
			}
		})
	}
}

func TestPRGitPushRefusesUnrelatedRemoteWithForkOwnerName(t *testing.T) {
	h := newHarness(t)
	r := newPRRepos(t)
	other := filepath.Join(r.root, "other.git")
	gitT(t, r.root, "clone", "-q", "--bare", r.origin, other)
	gitT(t, r.clone, "remote", "add", "contrib", other)
	gitT(t, r.clone, "checkout", "-q", "-b", "pr-5")
	commitFile(t, r.clone, "b.txt", "b\n")
	writeProviderConfig(t, r.clone, projects.ProviderGitea)
	withPushFakeForge(t, projects.ProviderGitea, github.PRHead{
		Branch: "fix", IsFork: true, Owner: "contrib", Repo: "app", HTTPSURL: forkWebURL,
	}, nil)
	h.savePRWorktree(r.clone, nil)

	_, err := h.call("git_push", fmt.Sprintf(`{"worktreePath":%q,"prNumber":5}`, r.clone))
	if err == nil || !strings.Contains(err.Error(), "Failed to add remote 'contrib'") {
		t.Fatalf("err = %v", err)
	}
	if gitT(t, other, "branch", "--list", "fix") != "" {
		t.Fatal("pushed to an unrelated repository")
	}
}

func TestPRFindRemoteByRepo(t *testing.T) {
	remotes := "a\thttps://git.example/x-contrib/app.git (fetch)\n" +
		"b\thttps://git.example/contrib/app2.git (fetch)\n" +
		"c\thttps://other.example/contrib/app.git (fetch)\n" +
		"d\tgit@git.example:Contrib/app.git (fetch)\n"
	if got := prFindRemoteByRepo(remotes, "https://git.example/contrib/app.git"); got != "d" {
		t.Fatalf("remote = %q, want d", got)
	}
	if got := prFindRemoteByRepo(remotes, "https://git.example/contrib/none.git"); got != "" {
		t.Fatalf("remote = %q, want none", got)
	}
}

func TestPRValidateCloneURL(t *testing.T) {
	for _, u := range []string{"https://h/a/b.git", "http://h:3000/a/b", "ssh://git@h:22/a/b.git", "git@h:a/b.git", "forgejo@h:a/b.git"} {
		if err := prValidateCloneURL(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	for _, u := range []string{"", "--upload-pack=x", "/srv/a.git", "file:///srv/a.git", "ext::sh -c x", "ext::sh", "a b:c"} {
		if prValidateCloneURL(u) == nil {
			t.Errorf("%q was accepted", u)
		}
	}
}

// The fork gets a commit from another person. A background fetch has already
// moved the tracking ref, so --force-with-lease alone would accept the push.
func TestPRGitPushToForkStopsOnUnseenCommits(t *testing.T) {
	for _, provider := range []projects.GitProvider{projects.ProviderGitHub, projects.ProviderGitLab, projects.ProviderGitea} {
		t.Run(string(provider), func(t *testing.T) {
			h := newHarness(t)
			r := newPRRepos(t)
			fork := filepath.Join(r.root, "contrib", "app.git")
			gitT(t, r.root, "clone", "-q", "--bare", r.origin, fork)
			gitT(t, fork, "branch", "fix", "main")
			gitT(t, r.clone, "config", "url."+fork+".insteadOf", forkWebURL)
			if provider == projects.ProviderGitHub {
				gitT(t, r.clone, "remote", "add", "contrib", fork)
				fakeGh(t, h, `echo '{"headRefName":"fix","isCrossRepository":true,"headRepositoryOwner":{"login":"contrib"},"headRepository":{"name":"app"}}'`)
			} else {
				gitT(t, r.clone, "remote", "add", "contrib", forkWebURL)
				writeProviderConfig(t, r.clone, provider)
				withPushFakeForge(t, provider, github.PRHead{
					Branch: "fix", IsFork: true, Owner: "contrib", Repo: "app", HTTPSURL: forkWebURL,
				}, nil)
			}
			gitT(t, r.clone, "fetch", "-q", "contrib")
			gitT(t, r.clone, "checkout", "-q", "-b", "pr-5", "contrib/fix")
			commitFile(t, r.clone, "mine.txt", "1\n")
			h.savePRWorktree(r.clone, nil)
			push := fmt.Sprintf(`{"worktreePath":%q,"prNumber":5}`, r.clone)
			h.mustCall("git_push", push)

			// An amended commit is known here, so the push still replaces it.
			gitT(t, r.clone, "commit", "-q", "--amend", "-m", "amended")
			h.mustCall("git_push", push)
			if gitT(t, fork, "rev-parse", "fix") != gitT(t, r.clone, "rev-parse", "HEAD") {
				t.Fatal("amended commit was not pushed")
			}

			other := filepath.Join(r.root, "other")
			gitT(t, r.root, "clone", "-q", "-b", "fix", fork, other)
			gitT(t, other, "config", "user.email", "test@example.com")
			gitT(t, other, "config", "user.name", "Test")
			commitFile(t, other, "theirs.txt", "2\n")
			gitT(t, other, "push", "-q", "origin", "fix")
			theirs := gitT(t, fork, "rev-parse", "fix")
			gitT(t, r.clone, "fetch", "-q", "contrib")
			commitFile(t, r.clone, "mine2.txt", "3\n")

			_, err := h.call("git_push", push)
			if err == nil || !strings.Contains(err.Error(), "git pull --no-rebase contrib fix") {
				t.Fatalf("err = %v", err)
			}
			if gitT(t, fork, "rev-parse", "fix") != theirs {
				t.Fatal("the other person's commit was overwritten")
			}
			if gitT(t, r.origin, "branch", "--list", "pr-5") != "" {
				t.Fatal("stopped push fell back to origin")
			}

			gitT(t, r.clone, "pull", "-q", "--no-rebase", "--no-edit", "contrib", "fix")
			h.mustCall("git_push", push)
			if gitT(t, fork, "rev-parse", "fix") != gitT(t, r.clone, "rev-parse", "HEAD") {
				t.Fatal("push after the pull did not reach the fork")
			}
		})
	}
}

func TestPRGitPushToSameRepoStopsOnUnseenCommits(t *testing.T) {
	for _, provider := range []projects.GitProvider{projects.ProviderGitHub, projects.ProviderGitLab, projects.ProviderGitea} {
		t.Run(string(provider), func(t *testing.T) {
			h := newHarness(t)
			r := newPRRepos(t)
			if provider == projects.ProviderGitHub {
				fakeGh(t, h, `echo '{"headRefName":"pr-head","isCrossRepository":false}'`)
			} else {
				writeProviderConfig(t, r.clone, provider)
				withPushFakeForge(t, provider, github.PRHead{Branch: "pr-head"}, nil)
			}
			gitT(t, r.clone, "checkout", "-q", "-b", "local-name")
			commitFile(t, r.clone, "mine.txt", "1\n")
			h.savePRWorktree(r.clone, nil)
			push := fmt.Sprintf(`{"worktreePath":%q,"prNumber":7}`, r.clone)
			h.mustCall("git_push", push)
			gitT(t, r.clone, "commit", "-q", "--amend", "-m", "amended")
			h.mustCall("git_push", push)

			other := filepath.Join(r.root, "other")
			gitT(t, r.root, "clone", "-q", "-b", "pr-head", r.origin, other)
			gitT(t, other, "config", "user.email", "test@example.com")
			gitT(t, other, "config", "user.name", "Test")
			commitFile(t, other, "theirs.txt", "2\n")
			gitT(t, other, "push", "-q", "origin", "pr-head")
			theirs := gitT(t, r.origin, "rev-parse", "pr-head")
			gitT(t, r.clone, "fetch", "-q", "origin")

			_, err := h.call("git_push", push)
			if err == nil || !strings.Contains(err.Error(), "git pull --no-rebase origin pr-head") {
				t.Fatalf("err = %v", err)
			}
			if gitT(t, r.origin, "rev-parse", "pr-head") != theirs {
				t.Fatal("the other person's commit was overwritten")
			}
			if gitT(t, r.origin, "branch", "--list", "local-name") != "" {
				t.Fatal("stopped push fell back to a new branch")
			}
		})
	}
}
