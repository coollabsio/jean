package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/background"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
	"github.com/coollabsio/jean/internal/terminal"
)

// Worktree and project removal: delete_worktree, remove_project, the
// merged-PR cleanup hook and cleanup_unused_pr_remotes.

func init() {
	core.CommandRequired("delete_worktree", []string{"worktree_id"}, lcDeleteWorktreeCmd)
	core.CommandRequired("remove_project", []string{"project_id"}, lcRemoveProjectCmd)
	background.SetMergedPRCleanup(lcCleanupWorktreeForMergedPR)
}

type lcDeleteWorktreeArgs struct {
	WorktreeID   string `json:"worktreeId"`
	SkipTeardown *bool  `json:"skipTeardown"`
}

func lcDeleteWorktreeCmd(_ context.Context, rt *core.Runtime, a lcDeleteWorktreeArgs) (any, error) {
	if err := lcDeleteWorktree(rt, a.WorktreeID, a.SkipTeardown != nil && *a.SkipTeardown, nil); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// lcDeleteWorktree removes the record at once and the checkout and branch in
// the background, reporting through worktree:deleting, worktree:deleted and
// worktree:delete_error. A failed teardown or checkout removal restores the
// record. An id already gone from storage is a no-op.
func lcDeleteWorktree(rt *core.Runtime, worktreeID string, skipTeardown bool, mergedPR *uint32) error {
	if mergedPR == nil && projects.CancelWorktreeProcesses != nil {
		projects.CancelWorktreeProcesses(rt, worktreeID)
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	found := data.FindWorktree(worktreeID)
	if found == nil {
		log.Printf("Worktree %s not found in storage, treating delete as done", worktreeID)
		return nil
	}
	worktree := *found
	// Never delete a base session: its path is the project checkout.
	if worktree.SessionType == projects.SessionBase {
		return errors.New("Cannot delete a base session. Use the project settings to manage the base branch.")
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil {
		return errProjectNotFound(worktree.ProjectID)
	}
	projectPath := project.Path
	if mergedPR != nil && (lcMergedPRCleanup(data, worktreeID, *mergedPR) != lcMergedDelete || !lcSafeToClean(rt, worktree)) {
		return nil
	}

	teardownScript := ""
	if !skipTeardown {
		if config := projects.ResolveJeanConfig(worktree.Path, projectPath); config != nil {
			teardownScript = deref(config.Scripts.Teardown)
		}
	}

	// Remove the record synchronously so a concurrent save cannot resurrect it.
	recordsMu.Lock()
	data, err = projects.LoadProjectsData(rt)
	if err == nil {
		if mergedPR != nil {
			latest := data.FindWorktree(worktreeID)
			if lcMergedPRCleanup(data, worktreeID, *mergedPR) != lcMergedDelete ||
				latest.Path != worktree.Path || latest.Branch != worktree.Branch {
				recordsMu.Unlock()
				return nil
			}
		}
		data.RemoveWorktree(worktreeID)
		err = projects.SaveProjectsData(rt, data)
	}
	recordsMu.Unlock()
	if err != nil {
		return err
	}

	// After the removal, so the reference check sees the remaining worktrees.
	if mergedPR == nil {
		lcCleanupUnusedPRRemotes(data, worktreeID, projectPath, deref(worktree.PRPushRemote), worktree.Branch)
	}

	lcEmit(rt, "worktree:deleting", projects.WorktreeDeletingEvent{ID: worktreeID, ProjectID: worktree.ProjectID})

	sessionIDs := lcSessionIDs(rt, worktreeID)
	go lcRemoveCheckout(rt, worktree, projectPath, teardownScript, sessionIDs, mergedPR != nil)
	return nil
}

// lcRemoveCheckout is delete_worktree's background half.
func lcRemoveCheckout(rt *core.Runtime, worktree projects.Worktree, projectPath, teardownScript string, sessionIDs []string, automatic bool) {
	fail := func(restore bool, message string) {
		if restore {
			lcRestoreWorktree(rt, worktree)
		}
		lcEmit(rt, "worktree:delete_error", projects.WorktreeDeleteErrorEvent{
			ID: worktree.ID, ProjectID: worktree.ProjectID, Error: message,
		})
	}

	var teardownOutput *string
	// A checkout deleted or emptied outside Jean would fail the script and
	// block the cleanup of a worktree that no longer exists.
	checkoutExists := platform.Exists(filepath.Join(worktree.Path, ".git"))
	if teardownScript != "" && !checkoutExists {
		log.Printf("Background: Worktree checkout missing at %s, skipping teardown script", worktree.Path)
	}
	if teardownScript != "" && checkoutExists {
		output, err := runTeardownScript(worktree.Path, projectPath, worktree.Branch, teardownScript)
		if err != nil {
			log.Printf("Background: Teardown script failed: %v", err)
			fail(true, fmt.Sprintf("Teardown script failed: %v", err))
			return
		}
		if output != "" {
			teardownOutput = &output
		}
	}

	if automatic {
		// Teardown can change the checkout. Never force an automatic removal.
		if !lcSafeToClean(rt, worktree) {
			fail(true, "Worktree changed during merge cleanup")
			return
		}
		result, err := runGit(projectPath, "worktree", "remove", "--", worktree.Path)
		if err != nil || !result.ok {
			fail(true, "Could not safely remove merged worktree: "+result.stderr)
			return
		}
	} else if err := removeWorktree(projectPath, worktree.Path); err != nil {
		log.Printf("Background: Failed to remove worktree: %v", err)
		fail(true, err.Error())
		return
	}
	if automatic {
		// Keep the remote until the final safety check and checkout removal.
		if data, err := projects.LoadProjectsData(rt); err == nil {
			lcCleanupUnusedPRRemotes(data, worktree.ID, projectPath, deref(worktree.PRPushRemote), worktree.Branch)
		}
		// A branch can advance after the checkout is removed. Let Git refuse
		// an unmerged branch, including a squash merge without an upstream.
		_, _ = runGit(projectPath, "branch", "-d", "--", worktree.Branch)
	} else if err := deleteBranch(projectPath, worktree.Branch); err != nil {
		log.Printf("Background: Failed to delete branch: %v", err)
		fail(false, err.Error())
		return
	}

	lcDeleteSessionFiles(rt, worktree.ID, sessionIDs)
	// Also drop the pre-index sessions/<id>.json; the index file holds the
	// sessions now.
	if dir, err := store.SessionsDir(rt); err == nil {
		lcRemoveFile(filepath.Join(dir, store.SanitizeFilename(worktree.ID)+".json"), "sessions file")
	}

	lcEmit(rt, "worktree:deleted", projects.WorktreeDeletedEvent{
		ID: worktree.ID, ProjectID: worktree.ProjectID, TeardownOutput: teardownOutput,
	})
}

// lcRestoreWorktree re-adds a record whose deletion failed.
func lcRestoreWorktree(rt *core.Runtime, worktree projects.Worktree) {
	recordsMu.Lock()
	defer recordsMu.Unlock()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		log.Printf("Failed to load projects data for restore: %v", err)
		return
	}
	data.AddWorktree(worktree)
	if err := projects.SaveProjectsData(rt, data); err != nil {
		log.Printf("Failed to restore worktree in storage: %v", err)
	}
}

// lcSessionIDs lists a worktree's session ids; unreadable sessions give none.
func lcSessionIDs(rt *core.Runtime, worktreeID string) []string {
	sessions, err := store.LoadSessions(rt, worktreeID)
	if err != nil {
		return nil
	}
	ids := make([]string, 0, len(sessions.Sessions))
	for _, s := range sessions.Sessions {
		ids = append(ids, s.ID)
	}
	return ids
}

// lcDeleteSessionFiles deletes the sessions' data, their combined-context
// files and the worktree's session index.
func lcDeleteSessionFiles(rt *core.Runtime, worktreeID string, sessionIDs []string) {
	for _, sid := range sessionIDs {
		if err := store.DeleteSessionData(rt, sid); err != nil {
			log.Printf("Failed to delete session data for %s: %v", sid, err)
		}
		store.CleanupCombinedContextFiles(rt, sid)
	}
	if path, err := store.IndexPath(rt, worktreeID); err == nil {
		lcRemoveFile(path, "sessions file")
	}
}

func lcRemoveFile(path, what string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("Failed to delete %s: %v", what, err)
	}
}

func lcEmit(rt *core.Runtime, event string, payload any) {
	if err := rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s event: %v", event, err)
	}
}

// =============================================================================
// remove_project
// =============================================================================

type lcRemoveProjectArgs struct {
	ProjectID string `json:"projectId"`
}

func lcRemoveProjectCmd(_ context.Context, rt *core.Runtime, a lcRemoveProjectArgs) (any, error) {
	if err := lcRemoveProject(rt, a.ProjectID); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// lcRemoveProject drops a project from Jean and keeps its files on disk. Only
// active worktrees block it: the base session and worktrees an older Jean
// archived go with the project, sessions included.
func lcRemoveProject(rt *core.Runtime, projectID string) error {
	recordsMu.Lock()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		recordsMu.Unlock()
		return err
	}
	dropped, err := lcDropProject(rt, data, projectID)
	if err == nil {
		err = projects.SaveProjectsData(rt, data)
	}
	recordsMu.Unlock()
	if err != nil {
		return err
	}

	for _, w := range dropped {
		lcEmit(rt, "worktree:deleted", projects.WorktreeDeletedEvent{ID: w.ID, ProjectID: projectID})
		lcDeleteSessionFiles(rt, w.ID, lcSessionIDs(rt, w.ID))
	}
	// The sessions an older Jean preserved when it closed the base session.
	if path, err := store.BaseIndexPath(rt, projectID); err == nil {
		lcRemoveFile(path, "base sessions file for project "+projectID)
	}
	return nil
}

// lcDropProject removes the project, its worktree records and the links other
// projects hold to it from data, and returns the dropped worktrees.
func lcDropProject(rt *core.Runtime, data *projects.ProjectsData, projectID string) ([]projects.Worktree, error) {
	if p := data.FindProject(projectID); p != nil && p.IsFolder {
		return nil, errors.New("Cannot remove: this is a folder, not a project.")
	}
	var dropped []projects.Worktree
	for _, w := range data.Worktrees {
		if w.ProjectID != projectID {
			continue
		}
		if w.ArchivedAt == nil && w.SessionType != projects.SessionBase {
			return nil, errors.New("Cannot remove project with existing worktrees. Delete worktrees first.")
		}
		dropped = append(dropped, w)
	}
	for _, w := range dropped {
		if projects.CancelWorktreeProcesses != nil {
			projects.CancelWorktreeProcesses(rt, w.ID)
		}
		data.RemoveWorktree(w.ID)
	}
	for i := range data.Projects {
		other := &data.Projects[i]
		kept := other.LinkedProjectIDs[:0]
		for _, id := range other.LinkedProjectIDs {
			if id != projectID {
				kept = append(kept, id)
			}
		}
		other.LinkedProjectIDs = kept
	}
	if _, ok := data.RemoveProject(projectID); !ok {
		return nil, errProjectNotFound(projectID)
	}
	return dropped, nil
}

// =============================================================================
// PR remotes and the merged-PR cleanup
// =============================================================================

// lcRemoteStillReferenced reports whether a worktree other than excludeID
// pushes to or bases on remote.
func lcRemoteStillReferenced(data *projects.ProjectsData, excludeID, remote string) bool {
	for _, w := range data.Worktrees {
		if w.ID != excludeID && (deref(w.PRPushRemote) == remote || deref(w.BaseRemote) == remote) {
			return true
		}
	}
	return false
}

// lcCleanupUnusedPRRemotes removes the remembered PR push remote and the
// branch's configured remote (what `gh pr checkout` adds for forks) once no
// other worktree references them. origin is never removed.
func lcCleanupUnusedPRRemotes(data *projects.ProjectsData, excludeID, repoPath, prPushRemote, branch string) {
	var candidates []string
	if isEphemeralPRRemote(prPushRemote) {
		candidates = append(candidates, prPushRemote)
	}
	if configured := configuredBranchRemote(repoPath, branch); isEphemeralPRRemote(configured) && !slices.Contains(candidates, configured) {
		candidates = append(candidates, configured)
	}
	for _, remote := range candidates {
		if lcRemoteStillReferenced(data, excludeID, remote) {
			continue
		}
		tryRemoveEphemeralRemote(repoPath, remote)
	}
}

// lcMergedAction is what to do with a worktree whose linked PR was merged.
type lcMergedAction int

const (
	lcMergedSkip    lcMergedAction = iota // gone, or re-linked to another PR
	lcMergedDelete                        // remove it like a manual delete
	lcMergedClearPR                       // it uses the project checkout: only unlink the PR
)

func lcMergedPRCleanup(data *projects.ProjectsData, worktreeID string, prNumber uint32) lcMergedAction {
	w := data.FindWorktree(worktreeID)
	if w == nil || w.PRNumber == nil || *w.PRNumber != prNumber {
		return lcMergedSkip
	}
	if w.SessionType == projects.SessionBase {
		return lcMergedClearPR
	}
	if p := data.FindProject(w.ProjectID); p != nil && p.Path == w.Path {
		return lcMergedClearPR
	}
	return lcMergedDelete
}

// lcCleanupWorktreeForMergedPR cleans up after a merged PR. It is run by the
// PR status poller after a merge when auto_delete_worktree_on_pr_merged is on.
func lcCleanupWorktreeForMergedPR(rt *core.Runtime, worktreeID string, prNumber uint32) error {
	prefs, err := preferences.Load(rt)
	if err != nil || !prefs.AutoDeleteWorktreeOnPRMerged {
		return nil
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	switch lcMergedPRCleanup(data, worktreeID, prNumber) {
	case lcMergedDelete:
		return lcDeleteWorktree(rt, worktreeID, false, &prNumber)
	case lcMergedClearPR:
		log.Printf("PR #%d merged: unlinking it from base session %s", prNumber, worktreeID)
		// Dispatching clear_worktree_pr also emits the "projects" invalidation.
		args, _ := json.Marshal(map[string]string{"worktreeId": worktreeID})
		_, err := core.Dispatch(context.Background(), rt, "clear_worktree_pr", args)
		return err
	}
	return nil
}

// lcSafeToClean requires positive evidence that the checked-out branch is
// clean and all its commits are reachable from a remote-tracking ref.
func lcSafeToClean(rt *core.Runtime, w projects.Worktree) bool {
	if terminal.HasActiveWorktreeTerminal(w.Path) {
		return false
	}
	index, err := store.LoadIndex(rt, w.ID)
	if err != nil {
		return false
	}
	for _, session := range index.Sessions {
		if registry.IsSessionActivelyManaged(session.ID) {
			return false
		}
		meta, err := store.LoadMetadata(rt, session.ID)
		if err != nil {
			return false
		}
		if meta != nil {
			if len(meta.QueuedMessages) != 0 || meta.WaitingForInput {
				return false
			}
			for _, run := range meta.Runs {
				if run.Status == model.RunRunning || run.Status == model.RunResumable {
					return false
				}
			}
		}
	}
	branch, err := runGit(w.Path, "symbolic-ref", "--short", "HEAD")
	if err != nil || !branch.ok || strings.TrimSpace(branch.stdout) != w.Branch {
		return false
	}
	status, err := runGit(w.Path, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none")
	if err != nil || !status.ok || status.stdout != "" {
		return false
	}
	local, err := runGit(w.Path, "rev-list", "-1", "HEAD", "--not", "--remotes")
	return err == nil && local.ok && local.stdout == ""
}
