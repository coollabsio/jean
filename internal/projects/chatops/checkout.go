package chatops

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// checkout_pr (commands.rs): a new worktree on a GitHub PR's branch (GitLab:
// MR). The PR is read with `gh pr view` up front; the goroutine creates the
// worktree on a temp branch, switches it to the PR with `gh pr checkout` (or
// a plain git fetch of the PR head when the local branch name collides), runs
// the setup script, writes the PR context file and saves the record.

func init() {
	core.CommandRequired("checkout_pr", []string{"project_id", "pr_number"}, coCheckoutPRCmd)
}

type coArgs struct {
	ProjectID string `json:"projectId"`
	PRNumber  uint32 `json:"prNumber"`
}

func coCheckoutPRCmd(_ context.Context, rt *core.Runtime, a coArgs) (projects.Worktree, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return projects.Worktree{}, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return projects.Worktree{}, errProjectNotFound(a.ProjectID)
	}
	projectID, projectPath, projectName := project.ID, project.Path, project.Name
	defaultBranch, customDir := project.DefaultBranch, deref(project.WorktreesDir)

	detail, err := github.GetPR(rt, projectPath, a.PRNumber, "")
	if err != nil {
		return projects.Worktree{}, err
	}
	// The head name comes from the PR author. It becomes a local branch
	// name that git commands take as an argument.
	if strings.HasPrefix(detail.HeadRefName, "-") {
		return projects.Worktree{}, fmt.Errorf("Invalid PR head branch: %s (must not start with '-')", detail.HeadRefName)
	}
	// Persist the PR link like create/link PR, so PR actions work at once.
	var prURL *string
	if strings.TrimSpace(detail.URL) != "" {
		prURL = core.Ptr(detail.URL)
	}
	// Prefer the PR's target branch, so status and diff compare against the
	// base GitHub uses.
	preferredBase := detail.BaseRefName
	if preferredBase == "" {
		preferredBase = defaultBranch
	}
	base, err := getValidBaseBranch(projectPath, preferredBase)
	if err != nil {
		return projects.Worktree{}, err
	}
	worktreesDir, err := projects.ProjectWorktreesDir(projectName, customDir)
	if err != nil {
		return projects.Worktree{}, err
	}
	if data, err = coDropArchivedPRRecords(rt, projectID, a.PRNumber); err != nil {
		return projects.Worktree{}, err
	}
	if project = data.FindProject(projectID); project == nil {
		return projects.Worktree{}, errProjectNotFound(projectID)
	}

	pr := &github.PullRequestContext{
		Number:      a.PRNumber,
		Title:       detail.Title,
		Body:        detail.Body,
		HeadRefName: detail.HeadRefName,
		BaseRefName: detail.BaseRefName,
		Comments:    detail.Comments,
		Reviews:     detail.Reviews,
	}
	ctx := worktreeContexts{PR: pr}
	// pr-<n>-<head>, then -2, -3... among active records. Leftover
	// directories are cleaned up in the background.
	name := cwWorktreeName(data, project, cwCreateArgs{worktreeContexts: ctx})
	job := &cwJob{
		id:           core.NewUUID(),
		projectID:    projectID,
		projectPath:  projectPath,
		projectName:  projectName,
		worktreesDir: worktreesDir,
		name:         name,
		path:         filepath.Join(worktreesDir, name),
		base:         base,
		autoOpen:     true,
		createdAt:    core.NowSecs(),
		ctx:          ctx,
	}

	// The branch is the PR's head until gh pr checkout reports the real one.
	creating := job.creatingEvent()
	creating.Branch = detail.HeadRefName
	job.emit(rt, "worktree:creating", creating)
	pending := job.record(detail.HeadRefName, nil, nil, nil)
	pending.PRURL = prURL
	go exRecovering(rt, job, "Internal error: PR checkout failed unexpectedly", func() {
		coRun(rt, job, prURL)
	})
	return pending, nil
}

// coDropArchivedPRRecords removes legacy archived records of the PR, so they
// do not take part in name dedup, and returns the current data.
func coDropArchivedPRRecords(rt *core.Runtime, projectID string, prNumber uint32) (*projects.ProjectsData, error) {
	recordsMu.Lock()
	defer recordsMu.Unlock()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	kept := data.Worktrees[:0:0]
	for _, w := range data.Worktrees {
		if w.ProjectID == projectID && w.PRNumber != nil && *w.PRNumber == prNumber && w.ArchivedAt != nil {
			continue
		}
		kept = append(kept, w)
	}
	if len(kept) == len(data.Worktrees) {
		return data, nil
	}
	log.Printf("[checkout_pr] Removing legacy archived worktree records for PR #%d from data", prNumber)
	data.Worktrees = kept
	if err := projects.SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	return data, nil
}

func coRun(rt *core.Runtime, j *cwJob, prURL *string) {
	coRemoveLeftoverDir(j.projectPath, j.path)

	// Start from the freshly fetched base when the fetch works.
	startPoint := j.base
	if err := gitFetch(j.projectPath, j.base, ""); err == nil {
		startPoint = "origin/" + j.base
	} else {
		log.Printf("Failed to fetch base branch: %v, falling back to local %s", err, j.base)
	}

	// A worktree on a temp branch gives gh pr checkout a directory to run in.
	tempBranch := fmt.Sprintf("pr-%d-temp-%s", j.ctx.PR.Number, core.NewUUID()[:8])
	if err := createWorktree(j.projectPath, j.path, tempBranch, startPoint); err != nil {
		log.Printf("Background: Failed to create worktree: %v", err)
		j.fail(rt, err.Error())
		return
	}
	branch, err := coCheckoutPRBranch(rt, j, tempBranch)
	if err != nil {
		log.Printf("Background: Failed to checkout PR: %v", err)
		j.fail(rt, err.Error())
		return
	}
	// Remember a fork remote gh pr checkout added, so clearing the PR can
	// remove it later.
	pushRemote, pushBranch := cwDetectEphemeralPRPushTarget(j.projectPath, branch)

	setup := exRunSetupScript(j.path, j.projectPath, branch)
	j.ctx.write(rt, j.projectPath, j.projectName, j.id)

	worktree, err := exSaveRecord(rt, j, branch, func(w *projects.Worktree) {
		w.PRURL = prURL
		w.PRPushRemote = pushRemote
		w.PRPushBranch = pushBranch
		setup.apply(w)
	})
	if err != nil {
		j.fail(rt, err.Error())
		return
	}
	j.emit(rt, "worktree:created", projects.WorktreeCreatedEvent{Worktree: worktree, AutoOpenInJean: true})
}

// coRemoveLeftoverDir removes the directory of an earlier checkout of this
// PR whose deletion has not finished.
func coRemoveLeftoverDir(projectPath, path string) {
	if !platform.Exists(path) {
		return
	}
	log.Printf("[checkout_pr bg] Removing leftover directory at %s", path)
	if err := removeWorktree(projectPath, path); err != nil {
		log.Printf("[checkout_pr bg] remove_worktree failed: %v", err)
	}
	// Rust force-removes whatever is left. Never the project itself.
	if platform.Exists(path) && !samePath(path, projectPath) {
		_ = os.RemoveAll(path)
	}
}

// coCheckoutPRBranch is cwJob.checkoutPR plus checkout_pr's upstream
// tracking: a PR fetched by hand (local name collision) tracks
// origin/<head>, unless head is the base, where origin/<head> is not the PR.
func coCheckoutPRBranch(rt *core.Runtime, j *cwJob, tempBranch string) (string, error) {
	pr := j.ctx.PR
	_, collision := cwPRLocalBranchName(j.projectPath, pr.Number, pr.HeadRefName, pr.BaseRefName)
	branch, err := j.checkoutPR(rt, tempBranch)
	if err != nil {
		return "", err
	}
	if collision && pr.HeadRefName != pr.BaseRefName {
		if err := setUpstreamTracking(j.projectPath, branch, pr.HeadRefName); err != nil {
			log.Printf("Background: Failed to set upstream tracking: %v", err)
		}
	}
	return branch, nil
}
