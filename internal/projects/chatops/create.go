package chatops

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/big"
	"path/filepath"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/integrations/linear"
	"github.com/coollabsio/jean/internal/integrations/orbit"
	"github.com/coollabsio/jean/internal/integrations/plane"
	"github.com/coollabsio/jean/internal/integrations/sentry"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// create_worktree. The command returns a pending worktree at
// once and does the git work in a goroutine, which reports progress with
// worktree:creating, worktree:created, worktree:setup_complete,
// worktree:branch_exists, worktree:path_exists and worktree:error.

func init() {
	core.CommandRequired("create_worktree", []string{"project_id"}, cwCreateWorktreeCmd)
}

// cwCreateArgs are the create_worktree dispatch arguments.
type cwCreateArgs struct {
	ProjectID  string  `json:"projectId"`
	BaseBranch *string `json:"baseBranch"`
	// FromLocalBase starts the new branch at the local base branch, so a
	// worktree stacked on another worktree's branch gets its unpushed commits.
	FromLocalBase bool `json:"fromLocalBase"`
	worktreeContexts
	CustomName     *string `json:"customName"`
	AutoOpenInJean *bool   `json:"autoOpenInJean"`
	Origin         *string `json:"origin"`
}

func cwCreateWorktreeCmd(_ context.Context, rt *core.Runtime, a cwCreateArgs) (projects.Worktree, error) {
	return cwCreateWorktree(rt, a)
}

// cwJob is everything the background steps need. name and path change only
// when an auto-fix worktree is renamed to resolve a conflict.
type cwJob struct {
	id, projectID            string
	projectPath, projectName string
	worktreesDir             string
	name, path               string
	base                     string
	baseRemote               *string // set for a remote-qualified base like fork/main
	localBase                bool    // start at the local base branch (stacked worktrees)
	autoPull                 bool
	origin                   *projects.WorktreeOrigin
	autoOpen                 bool
	createdAt                uint64
	ctx                      worktreeContexts
}

func cwCreateWorktree(rt *core.Runtime, a cwCreateArgs) (projects.Worktree, error) {
	origin, err := cwParseWorktreeOrigin(a.Origin)
	if err != nil {
		return projects.Worktree{}, err
	}
	if a.CustomName != nil {
		if err := cwValidateCustomName(*a.CustomName); err != nil {
			return projects.Worktree{}, err
		}
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return projects.Worktree{}, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return projects.Worktree{}, errProjectNotFound(a.ProjectID)
	}

	base, baseRemote, err := cwResolveBase(project, a)
	if err != nil {
		return projects.Worktree{}, err
	}
	autoPull := false
	if a.PR == nil {
		prefs, err := preferences.Load(rt)
		autoPull = err == nil && prefs.AutoPullBaseBranch
	}
	name := cwWorktreeName(data, project, a)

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
		path:         filepath.Join(worktreesDir, projects.SanitizeFolderName(name)),
		base:         base,
		baseRemote:   baseRemote,
		localBase:    a.FromLocalBase,
		autoPull:     autoPull,
		origin:       origin,
		autoOpen:     a.AutoOpenInJean == nil || *a.AutoOpenInJean,
		createdAt:    core.NowSecs(),
		ctx:          a.worktreeContexts,
	}

	job.emit(rt, "worktree:creating", job.creatingEvent())
	pending := job.record(name, nil, nil, nil) // order 0: saveRecord sets the real one
	go job.runRecovering(rt)
	return pending, nil
}

// cwValidateCustomName refuses names git would misuse: a leading '-' reads
// as a git option, and an empty name makes the worktree
// path the project's worktrees directory itself.
func cwValidateCustomName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("Invalid worktree name: name is empty")
	}
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("Invalid worktree name: %s (must not start with '-')", name)
	}
	return nil
}

// cwParseWorktreeOrigin parses the optional origin argument; an unknown
// value is an error.
func cwParseWorktreeOrigin(origin *string) (*projects.WorktreeOrigin, error) {
	if origin == nil {
		return nil, nil
	}
	switch o := projects.WorktreeOrigin(*origin); o {
	case projects.OriginAutoFix, projects.OriginManual:
		return &o, nil
	}
	return nil, fmt.Errorf("Unsupported worktree origin: %s", *origin)
}

// cwShouldAutoResolveConflict reports whether a name conflict resolves
// itself: auto-fix worktrees rename themselves instead of asking the user.
func cwShouldAutoResolveConflict(origin *projects.WorktreeOrigin) bool {
	return origin != nil && *origin == projects.OriginAutoFix
}

// cwResolveBase picks the base branch: the requested one, the PR's target
// branch, or the project default. A remote-qualified base (fork/main) must
// exist as a remote-tracking ref and returns its remote; other bases fall
// back through getValidBaseBranch.
func cwResolveBase(project *projects.Project, a cwCreateArgs) (string, *string, error) {
	preferred := project.DefaultBranch
	switch {
	case a.BaseBranch != nil:
		preferred = *a.BaseBranch
	case a.PR != nil && a.PR.BaseRefName != "":
		preferred = a.PR.BaseRefName
	}
	if remote, branch, ok := splitRemoteQualifiedBase(project.Path, preferred); ok {
		if !remoteTrackingBranchExists(project.Path, remote, branch) {
			return "", nil, fmt.Errorf("Base branch '%s/%s' not found locally. Fetch '%s' first.", remote, branch, remote)
		}
		return branch, &remote, nil
	}
	base, err := getValidBaseBranch(project.Path, preferred)
	return base, nil, err
}

// cwWorktreeName is the custom name, else a name derived from the first
// context (PR, security, advisory, Linear, Plane, Orbit, Sentry, discussion, issue)
// made unique with -2, -3..., else a random workspace name.
func cwWorktreeName(data *projects.ProjectsData, project *projects.Project, a cwCreateArgs) string {
	if a.CustomName != nil {
		// Uniqueness is enforced later via worktree:branch_exists / worktree:path_exists.
		return *a.CustomName
	}
	c := a.worktreeContexts
	var derived string
	switch {
	case c.PR != nil:
		derived = cwPRWorktreeName(c.PR.Number, c.PR.HeadRefName)
	case c.Security != nil:
		derived = github.BranchNameFromSecurityAlert(c.Security.Number, c.Security.PackageName, c.Security.Summary)
	case c.Advisory != nil:
		derived = github.BranchNameFromAdvisory(c.Advisory.GhsaID, c.Advisory.Summary)
	case c.Linear != nil:
		derived = linear.GenerateBranchName(c.Linear.Identifier, c.Linear.Title)
	case c.Plane != nil:
		derived = plane.GenerateBranchName(c.Plane.Identifier, c.Plane.Title)
	case c.Orbit != nil:
		derived = orbit.GenerateBranchName(c.Orbit.Identifier, c.Orbit.Title)
	case c.Sentry != nil:
		derived = sentry.GenerateBranchName(c.Sentry.ShortID, c.Sentry.Title)
	case c.Discussion != nil:
		derived = github.BranchNameFromDiscussion(c.Discussion.Number, c.Discussion.Title)
	case c.Issue != nil:
		derived = github.BranchNameFromIssue(c.Issue.Number, c.Issue.Title)
	default:
		return projects.GenerateUniqueWorkspaceName(func(n string) bool {
			return data.WorktreeNameExists(project.ID, n) || branchExists(project.Path, n)
		})
	}
	if !data.WorktreeNameExists(project.ID, derived) {
		return derived
	}
	for counter := 2; ; counter++ {
		if candidate := fmt.Sprintf("%s-%d", derived, counter); !data.WorktreeNameExists(project.ID, candidate) {
			return candidate
		}
	}
}

// cwPRWorktreeName is pr-<n>-<sanitized head>.
func cwPRWorktreeName(prNumber uint32, headRefName string) string {
	if head := projects.SanitizeFolderName(headRefName); head != "" {
		return fmt.Sprintf("pr-%d-%s", prNumber, head)
	}
	return fmt.Sprintf("pr-%d", prNumber)
}

// cwPRLocalBranchName is the PR's head name, or
// pr-<n>-<head> when that is the base branch or already a local branch.
func cwPRLocalBranchName(projectPath string, prNumber uint32, headRef, baseRef string) (string, bool) {
	if headRef == baseRef || branchExists(projectPath, headRef) {
		return fmt.Sprintf("pr-%d-%s", prNumber, headRef), true
	}
	return headRef, false
}

// prBranchClaims holds the local branch names of PR checkouts in progress,
// keyed by project path and branch. PRs from different forks can have the same
// head name (patch-1), and git knows the branch only after the checkout.
var prBranchClaims = struct {
	sync.Mutex
	names map[[2]string]bool
}{names: map[[2]string]bool{}}

// cwClaimPRLocalBranch is cwPRLocalBranchName that also avoids the names of
// other checkouts in progress. Call release after the checkout ends.
func cwClaimPRLocalBranch(projectPath string, prNumber uint32, headRef, baseRef string) (local string, collision bool, release func()) {
	prBranchClaims.Lock()
	defer prBranchClaims.Unlock()
	local, collision = cwPRLocalBranchName(projectPath, prNumber, headRef, baseRef)
	if !collision && prBranchClaims.names[[2]string{projectPath, local}] {
		local, collision = fmt.Sprintf("pr-%d-%s", prNumber, headRef), true
	}
	key := [2]string{projectPath, local}
	prBranchClaims.names[key] = true
	return local, collision, func() {
		prBranchClaims.Lock()
		defer prBranchClaims.Unlock()
		delete(prBranchClaims.names, key)
	}
}

// cwUniqueSuffixName returns name-<4 random
// alphanumerics>, free both as a worktree name and as a git branch.
func cwUniqueSuffixName(name, projectPath, projectID string, data *projects.ProjectsData) string {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for {
		suffix := make([]byte, 4)
		for i := range suffix {
			n, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
			if err != nil {
				panic(err)
			}
			suffix[i] = charset[n.Int64()]
		}
		candidate := name + "-" + string(suffix)
		if (data == nil || !data.WorktreeNameExists(projectID, candidate)) && !branchExists(projectPath, candidate) {
			return candidate
		}
	}
}

// cwDetectEphemeralPRPushTarget finds a fork
// remote that `gh pr checkout` configured for branch, so clearing the PR can
// remove it later.
func cwDetectEphemeralPRPushTarget(repoPath, branch string) (*string, *string) {
	remote := configuredBranchRemote(repoPath, branch)
	if remote == "" || !isEphemeralPRRemote(remote) {
		return nil, nil
	}
	return &remote, &branch
}

// =============================================================================
// Background steps
// =============================================================================

// runRecovering runs the job and turns a panic into worktree:error.
func (j *cwJob) runRecovering(rt *core.Runtime) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("Background thread panicked during worktree creation: %v", r)
			j.fail(rt, "Internal error: worktree creation failed unexpectedly")
		}
	}()
	j.run(rt)
}

func (j *cwJob) run(rt *core.Runtime) {
	startPoint := j.startPoint()
	if cwShouldAutoResolveConflict(j.origin) && !j.resolveConflicts(rt) {
		j.fail(rt, "Failed to auto-resolve worktree name conflict")
		return
	}
	if platform.Exists(j.path) {
		j.reportPathExists(rt)
		return
	}

	// A PR is checked out in a worktree on a temp branch, then `gh pr
	// checkout` switches it to the PR branch.
	newBranch, tempBranch := j.name, ""
	if j.ctx.PR != nil {
		tempBranch = fmt.Sprintf("pr-%d-temp-%s", j.ctx.PR.Number, core.NewUUID()[:8])
		newBranch = tempBranch
	} else if branchExists(j.projectPath, j.name) {
		j.reportBranchExists(rt)
		return
	}
	if err := createWorktree(j.projectPath, j.path, newBranch, startPoint); err != nil {
		log.Printf("Background: Failed to create worktree: %v", err)
		j.fail(rt, err.Error())
		return
	}

	branch := j.name
	var pushRemote, pushBranch *string
	if j.ctx.PR != nil {
		var err error
		if branch, _, err = j.checkoutPR(rt, tempBranch); err != nil {
			log.Printf("Background: Failed to checkout PR: %v", err)
			j.fail(rt, err.Error())
			return
		}
		pushRemote, pushBranch = cwDetectEphemeralPRPushTarget(j.projectPath, branch)
	}

	j.ctx.write(rt, j.projectPath, j.projectName, j.id)

	// The record carries setup_script without setup_output: "setup pending".
	var setupScript *string
	if config := projects.ResolveJeanConfig(j.path, j.projectPath); config != nil {
		setupScript = config.Scripts.Setup
	}
	worktree, err := j.saveRecord(rt, branch, setupScript, pushRemote, pushBranch)
	if err != nil {
		j.fail(rt, err.Error())
		return
	}
	// Emitted before the setup script so the user can start typing.
	j.emit(rt, "worktree:created", projects.WorktreeCreatedEvent{Worktree: worktree, AutoOpenInJean: j.autoOpen})

	if setupScript != nil {
		j.runSetup(rt, branch, *setupScript)
	}
}

// startPoint is the ref the new branch starts from. A remote-qualified base
// is fetched and used as <remote>/<base>. A local base (stacked worktree)
// uses the local branch. Otherwise origin/<base> wins over a possibly stale
// local branch, after a fetch when auto-pull is on.
func (j *cwJob) startPoint() string {
	if j.baseRemote != nil {
		remote := *j.baseRemote
		if err := gitFetch(j.projectPath, j.base, remote); err != nil {
			log.Printf("Failed to fetch %s/%s: %v", remote, j.base, err)
		}
		return remote + "/" + j.base
	}
	if j.localBase && branchExists(j.projectPath, j.base) {
		return j.base
	}
	if j.autoPull {
		err := gitFetch(j.projectPath, j.base, "")
		if err == nil {
			return "origin/" + j.base
		}
		log.Printf("Failed to fetch base branch %s: %v", j.base, err)
	}
	if remoteBranchExists(j.projectPath, j.base) || !branchExists(j.projectPath, j.base) {
		return "origin/" + j.base
	}
	return j.base
}

// resolveConflicts renames an auto-fix worktree (up to 10 times) until
// neither its path nor its branch exists. A PR worktree's branch is a temp
// branch, so only its path counts.
func (j *cwJob) resolveConflicts(rt *core.Runtime) bool {
	for range 10 {
		branchConflict := j.ctx.PR == nil && branchExists(j.projectPath, j.name)
		if !platform.Exists(j.path) && !branchConflict {
			return true
		}
		data, _ := projects.LoadProjectsData(rt)
		suggested := cwUniqueSuffixName(j.name, j.projectPath, j.projectID, data)
		log.Printf("Background: Auto-fix worktree conflict for %s; retrying with %s", j.name, suggested)
		j.name = suggested
		j.path = filepath.Join(j.worktreesDir, projects.SanitizeFolderName(j.name))
	}
	return false
}

func (j *cwJob) suggestedName(rt *core.Runtime) string {
	data, _ := projects.LoadProjectsData(rt)
	return cwUniqueSuffixName(j.name, j.projectPath, j.projectID, data)
}

func (j *cwJob) reportPathExists(rt *core.Runtime) {
	j.emit(rt, "worktree:path_exists", projects.WorktreePathExistsEvent{
		ID:              j.id,
		ProjectID:       j.projectID,
		Path:            j.path,
		SuggestedName:   j.suggestedName(rt),
		IssueContext:    cwRaw(j.ctx.Issue),
		PRContext:       cwRaw(j.ctx.PR),
		SecurityContext: cwRaw(j.ctx.Security),
		AdvisoryContext: cwRaw(j.ctx.Advisory),
		Origin:          j.origin,
	})
	// The error removes the pending worktree from the UI.
	j.fail(rt, "Directory already exists: "+j.path)
}

func (j *cwJob) reportBranchExists(rt *core.Runtime) {
	j.emit(rt, "worktree:branch_exists", projects.WorktreeBranchExistsEvent{
		ID:              j.id,
		ProjectID:       j.projectID,
		Branch:          j.name,
		SuggestedName:   j.suggestedName(rt),
		IssueContext:    cwRaw(j.ctx.Issue),
		PRContext:       cwRaw(j.ctx.PR),
		SecurityContext: cwRaw(j.ctx.Security),
		AdvisoryContext: cwRaw(j.ctx.Advisory),
		OrbitContext:    cwRaw(j.ctx.Orbit),
		Origin:          j.origin,
	})
	j.fail(rt, "Branch already exists: "+j.name)
}

// checkoutPR switches the new worktree from tempBranch to the PR branch and
// deletes tempBranch. On failure it removes the worktree and tempBranch.
// collision reports that the branch could not take the PR's head name.
func (j *cwJob) checkoutPR(rt *core.Runtime, tempBranch string) (branch string, collision bool, err error) {
	pr := j.ctx.PR
	local, collision, release := cwClaimPRLocalBranch(j.projectPath, pr.Number, pr.HeadRefName, pr.BaseRefName)
	defer release()
	cleanupStaleBranch(j.projectPath, local)

	if collision {
		// gh pr checkout would fetch into the conflicting ref: fetch the PR
		// head into the alternative name with plain git instead.
		remote, _ := github.RemoteNameForRepo(j.projectPath, pr.Repo)
		if err = fetchPRToBranch(j.projectPath, pr.Number, local, remote); err == nil {
			if err = checkoutBranch(j.path, local); err == nil {
				branch = local
			}
		}
	} else {
		branch, err = ghPRCheckout(j.path, pr.Number, local, gh.ResolveBinary(rt), pr.Repo)
	}
	if err != nil {
		_ = removeWorktree(j.projectPath, j.path)
		_ = deleteBranch(j.projectPath, tempBranch)
		return "", collision, err
	}
	if err := deleteBranch(j.projectPath, tempBranch); err != nil {
		log.Printf("Background: Failed to delete temp branch %s: %v", tempBranch, err)
	}
	return branch, collision, nil
}

// record is the worktree record for this job.
func (j *cwJob) record(branch string, setupScript, pushRemote, pushBranch *string) projects.Worktree {
	c := j.ctx
	w := projects.Worktree{
		ID:           j.id,
		ProjectID:    j.projectID,
		Name:         j.name,
		Path:         j.path,
		Branch:       branch,
		BaseBranch:   core.Ptr(j.base),
		BaseRemote:   j.baseRemote,
		CreatedAt:    j.createdAt,
		SetupScript:  setupScript,
		SessionType:  projects.SessionWorktree,
		PRPushRemote: pushRemote,
		PRPushBranch: pushBranch,
		Origin:       j.origin,
	}
	if c.PR != nil {
		w.PRNumber = core.Ptr(c.PR.Number)
	}
	if c.Issue != nil {
		w.IssueNumber = core.Ptr(c.Issue.Number)
	}
	if c.Linear != nil {
		w.LinearIssueIdentifier = core.Ptr(c.Linear.Identifier)
	}
	if c.Sentry != nil {
		w.SentryIssueShortID = core.Ptr(c.Sentry.ShortID)
	}
	if c.Plane != nil {
		w.PlaneWorkItemIdentifier = core.Ptr(c.Plane.Identifier)
	}
	if c.Orbit != nil {
		if link, ok := orbit.TaskLink(*c.Orbit); ok {
			w.OrbitTask = &link
		}
	}
	if c.Security != nil {
		w.SecurityAlertNumber = core.Ptr(c.Security.Number)
		w.SecurityAlertURL = c.Security.HTMLURL
	}
	if c.Advisory != nil {
		w.AdvisoryGHSAID = core.Ptr(c.Advisory.GhsaID)
		w.AdvisoryURL = c.Advisory.HTMLURL
	}
	return w
}

func (j *cwJob) creatingEvent() projects.WorktreeCreatingEvent {
	c := j.ctx
	e := projects.WorktreeCreatingEvent{
		ID:             j.id,
		ProjectID:      j.projectID,
		Name:           j.name,
		Path:           j.path,
		Branch:         j.name,
		Origin:         j.origin,
		AutoOpenInJean: j.autoOpen,
	}
	if c.PR != nil {
		e.PRNumber = core.Ptr(uint64(c.PR.Number))
	}
	if c.Issue != nil {
		e.IssueNumber = core.Ptr(uint64(c.Issue.Number))
	}
	if c.Security != nil {
		e.SecurityAlertNumber = core.Ptr(uint64(c.Security.Number))
	}
	if c.Advisory != nil {
		e.AdvisoryGHSAID = core.Ptr(c.Advisory.GhsaID)
	}
	return e
}

// saveRecord appends the worktree after the project's last one.
func (j *cwJob) saveRecord(rt *core.Runtime, branch string, setupScript, pushRemote, pushBranch *string) (projects.Worktree, error) {
	recordsMu.Lock()
	defer recordsMu.Unlock()
	w := j.record(branch, setupScript, pushRemote, pushBranch)
	err := projects.UpdateProjectsData(rt, func(data *projects.ProjectsData) error {
		var maxOrder uint32
		for _, other := range data.Worktrees {
			if other.ProjectID == j.projectID && other.Order > maxOrder {
				maxOrder = other.Order
			}
		}
		w.Order = maxOrder + 1
		data.AddWorktree(w)
		return nil
	})
	if err != nil {
		log.Printf("Background: Failed to save worktree data: %v", err)
		return projects.Worktree{}, fmt.Errorf("Failed to save worktree: %v", err)
	}
	return w, nil
}

// runSetup runs the jean.json setup script, stores its result on the
// record and emits worktree:setup_complete. A failing script is reported,
// not fatal.
func (j *cwJob) runSetup(rt *core.Runtime, branch, script string) {
	output, err := runSetupScript(j.path, j.projectPath, branch, script)
	success := err == nil
	if err != nil {
		log.Printf("Background: Setup script failed (continuing): %v", err)
		output = err.Error()
	}
	recordsMu.Lock()
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if w := data.FindWorktree(j.id); w != nil {
			w.SetupOutput = core.Ptr(output)
			w.SetupScript = core.Ptr(script)
			w.SetupSuccess = core.Ptr(success)
		}
		if err := projects.SaveProjectsData(rt, data); err != nil {
			log.Printf("Background: Failed to save setup results: %v", err)
		}
	}
	recordsMu.Unlock()
	j.emit(rt, "worktree:setup_complete", projects.WorktreeSetupCompleteEvent{
		ID:           j.id,
		ProjectID:    j.projectID,
		SetupOutput:  output,
		SetupScript:  script,
		SetupSuccess: success,
	})
}

func (j *cwJob) fail(rt *core.Runtime, message string) {
	j.emit(rt, "worktree:error", projects.WorktreeCreateErrorEvent{ID: j.id, ProjectID: j.projectID, Error: message})
}

func (j *cwJob) emit(rt *core.Runtime, event string, payload any) {
	if err := rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s event: %v", event, err)
	}
}

// cwRaw encodes an optional context for a conflict event; nil is null.
func cwRaw[T any](v *T) json.RawMessage {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}
