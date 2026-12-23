package orbit

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// restoreTimeout bounds the Orbit fetch of restoreWorktreeContext.
const restoreTimeout = 10 * time.Second

// restoreWorktreeContext writes the context of the Orbit task linked to a
// worktree again when it is missing. Worktree creation logs and skips a
// failed context write, and the worktree record keeps its orbit_task link.
// That link is the retry state: each read of the worktree's contexts fetches
// the task again until a write succeeds. A fetched task that is not the
// linked one (the project now uses another instance or workspace) is not
// written.
func restoreWorktreeContext(ctx context.Context, rt *core.Runtime, worktreeID string) {
	if worktreeID == "" {
		return
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return
	}
	w := data.FindWorktree(worktreeID)
	if w == nil || w.OrbitTask == nil {
		return
	}
	project := data.FindProject(w.ProjectID)
	if project == nil {
		return
	}
	link := *w.OrbitTask
	suffix := "-orbit-" + taskHash(link.InstanceURL, link.WorkspaceID, link.TaskID) + ".md"
	if slices.ContainsFunc(paths(rt, worktreeID, nil), func(p string) bool { return strings.HasSuffix(p, suffix) }) {
		return
	}
	c, _, err := clientFor(rt, project.ID)
	if err != nil {
		log.Printf("Orbit: Cannot restore the task context of worktree %s: %v", worktreeID, err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, restoreTimeout)
	defer cancel()
	detail, err := c.getTask(ctx, link.TaskID)
	if err != nil {
		log.Printf("Orbit: Cannot restore the task context of worktree %s: %v", worktreeID, err)
		return
	}
	got, ok := TaskLink(detail)
	if !ok || got.InstanceURL != link.InstanceURL || got.WorkspaceID != link.WorkspaceID || got.TaskID != link.TaskID {
		log.Printf("Orbit: Not restoring the task context of worktree %s: the configured Orbit instance or workspace changed", worktreeID)
		return
	}
	if _, err := WriteTaskContext(rt, project.Name, detail, worktreeID); err != nil {
		log.Printf("Orbit: Cannot restore the task context of worktree %s: %v", worktreeID, err)
	}
}
