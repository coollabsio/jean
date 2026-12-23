package chatops

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/integrations/linear"
	"github.com/coollabsio/jean/internal/integrations/orbit"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// create_worktree_from_existing_branch. Like create_worktree
// it returns a pending worktree and does the git work in a goroutine. Unlike
// it, the branch already exists, the branch's open PR is linked, and the
// setup script runs before the record is saved: worktree:created carries the
// setup result and no worktree:setup_complete follows.

func init() {
	core.CommandRequired("create_worktree_from_existing_branch", []string{"project_id", "branch_name"}, exCreateFromExistingBranchCmd)
}

// exArgs are the dispatch arguments. Only these six contexts are accepted.
type exArgs struct {
	ProjectID      string                       `json:"projectId"`
	BranchName     string                       `json:"branchName"`
	Issue          *github.IssueContext         `json:"issueContext"`
	PR             *github.PullRequestContext   `json:"prContext"`
	Security       *github.SecurityAlertContext `json:"securityContext"`
	Advisory       *github.AdvisoryContext      `json:"advisoryContext"`
	Linear         *linear.IssueContext         `json:"linearContext"`
	Orbit          *orbit.TaskDetail            `json:"orbitContext"`
	AutoOpenInJean *bool                        `json:"autoOpenInJean"`
}

func exCreateFromExistingBranchCmd(_ context.Context, rt *core.Runtime, a exArgs) (projects.Worktree, error) {
	// A leading '-' would read as a git option.
	if strings.HasPrefix(a.BranchName, "-") {
		return projects.Worktree{}, fmt.Errorf("Invalid branch name: %s (must not start with '-')", a.BranchName)
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return projects.Worktree{}, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return projects.Worktree{}, errProjectNotFound(a.ProjectID)
	}

	// `origin/next` checks out a local `next`, so name and store that branch.
	checkout := planExistingBranchCheckout(project.Path, a.BranchName)
	base, baseRemote := checkout.base()
	name := checkout.LocalBranch
	worktreesDir, err := projects.ProjectWorktreesDir(project.Name, deref(project.WorktreesDir))
	if err != nil {
		return projects.Worktree{}, err
	}
	job := &cwJob{
		id:           core.NewUUID(),
		projectID:    a.ProjectID,
		projectPath:  project.Path,
		projectName:  project.Name,
		worktreesDir: worktreesDir,
		name:         name,
		// The branch may contain '/': the folder name is sanitized.
		path:       filepath.Join(worktreesDir, projects.SanitizeFolderName(name)),
		base:       base,
		baseRemote: baseRemote,
		autoOpen:   a.AutoOpenInJean == nil || *a.AutoOpenInJean,
		createdAt:  core.NowSecs(),
		ctx: worktreeContexts{
			Issue: a.Issue, PR: a.PR, Security: a.Security, Advisory: a.Advisory, Linear: a.Linear, Orbit: a.Orbit,
		},
	}

	job.emit(rt, "worktree:creating", job.creatingEvent())
	pending := job.record(name, nil, nil, nil) // order 0: exSaveRecord sets the real one
	go exRecovering(rt, job, "Internal error: worktree creation failed unexpectedly", func() {
		exRun(rt, job, checkout)
	})
	return pending, nil
}

func exRun(rt *core.Runtime, j *cwJob, checkout existingBranchCheckout) {
	if platform.Exists(j.path) {
		j.reportPathExists(rt)
		return
	}
	if err := createWorktreeFromExistingBranch(j.projectPath, j.path, checkout); err != nil {
		log.Printf("Background: Failed to create worktree: %v", err)
		j.fail(rt, err.Error())
		return
	}

	// Link the branch's open PR before worktree:created, so every client
	// receives the linked worktree.
	var detected *detectPRResponse
	if j.ctx.PR == nil {
		pr, err := findOpenPRForBranch(context.Background(), rt, j.path)
		if err != nil {
			log.Printf("Background: Could not detect open PR for %s: %v", checkout.LocalBranch, err)
		}
		detected = pr
	}

	j.ctx.write(rt, j.projectPath, j.projectName, j.id)
	setup := exRunSetupScript(j.path, j.projectPath, j.name)

	worktree, err := exSaveRecord(rt, j, checkout.LocalBranch, func(w *projects.Worktree) {
		if detected != nil {
			w.PRNumber = core.Ptr(detected.PRNumber)
			w.PRURL = core.Ptr(detected.PRURL)
		}
		setup.apply(w)
	})
	if err != nil {
		j.fail(rt, err.Error())
		return
	}
	j.emit(rt, "worktree:created", projects.WorktreeCreatedEvent{Worktree: worktree, AutoOpenInJean: j.autoOpen})
}

// exRecovering runs fn and turns a panic into worktree:error with message.
func exRecovering(rt *core.Runtime, j *cwJob, message string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Background thread panicked: %v", r)
			j.fail(rt, message)
		}
	}()
	fn()
}

// exSetupResult is the outcome of the jean.json setup script; nil when the
// worktree has none.
type exSetupResult struct {
	output, script string
	success        bool
}

// exRunSetupScript runs the setup script before the record is saved, as
// create_worktree_from_existing_branch and checkout_pr do. A failing script
// is recorded, not fatal.
func exRunSetupScript(worktreePath, projectPath, branch string) *exSetupResult {
	config := projects.ResolveJeanConfig(worktreePath, projectPath)
	if config == nil || config.Scripts.Setup == nil {
		return nil
	}
	script := *config.Scripts.Setup
	output, err := runSetupScript(worktreePath, projectPath, branch, script)
	if err != nil {
		log.Printf("Background: Setup script failed (continuing): %v", err)
		return &exSetupResult{output: err.Error(), script: script}
	}
	return &exSetupResult{output: output, script: script, success: true}
}

func (s *exSetupResult) apply(w *projects.Worktree) {
	if s == nil {
		return
	}
	w.SetupOutput = core.Ptr(s.output)
	w.SetupScript = core.Ptr(s.script)
	w.SetupSuccess = core.Ptr(s.success)
}

// exSaveRecord appends the job's worktree, adjusted by finish, after the
// project's last one. cwJob.saveRecord cannot carry the setup result and PR
// link these commands store.
func exSaveRecord(rt *core.Runtime, j *cwJob, branch string, finish func(*projects.Worktree)) (projects.Worktree, error) {
	recordsMu.Lock()
	defer recordsMu.Unlock()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		log.Printf("Background: Failed to load projects data for saving: %v", err)
		return projects.Worktree{}, errors.New("Failed to load projects data")
	}
	w := j.record(branch, nil, nil, nil)
	finish(&w)
	w.Order = exNextOrder(data, j.projectID)
	data.AddWorktree(w)
	if err := projects.SaveProjectsData(rt, data); err != nil {
		log.Printf("Background: Failed to save worktree data: %v", err)
		return projects.Worktree{}, fmt.Errorf("Failed to save worktree: %v", err)
	}
	return w, nil
}

// exNextOrder is one past the highest order among the project's worktrees.
func exNextOrder(data *projects.ProjectsData, projectID string) uint32 {
	var maxOrder uint32
	for _, w := range data.Worktrees {
		if w.ProjectID == projectID && w.Order > maxOrder {
			maxOrder = w.Order
		}
	}
	return maxOrder + 1
}
