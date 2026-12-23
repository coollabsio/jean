package orbit

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/projects"
)

// A worktree whose creation failed to write the Orbit context gets it on the
// next read, once; a link to another workspace is not filled with the task of
// the configured one.
func TestMissingWorktreeContextIsRestoredFromTheLinkedTask(t *testing.T) {
	taskFetches := 0
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if lookupRoutes(w, r) {
			return
		}
		switch strings.TrimPrefix(r.URL.Path, "/api/public/v1") {
		case "/workspaces/" + ws + "/tasks/" + taskID:
			taskFetches++
			reply(w, 200, taskJSON(taskID, projA, todo, "ENG-7", "2026-12-01T10:00:00Z", ""))
		case "/workspaces/" + ws + "/tasks/" + taskID + "/comments":
			reply(w, 200, `{"items":[],"next_cursor":null}`)
		default:
			reply(w, 404, `{"title":"Not Found"}`)
		}
	})
	rt := newRuntime(t, &projects.OrbitProjectSettings{APIToken: ptr(token), BaseURL: ptr(f.url)})
	detail, err := GetTask(context.Background(), rt, "p1", taskID)
	if err != nil {
		t.Fatal(err)
	}
	link, ok := TaskLink(detail)
	if !ok {
		t.Fatalf("no link for %+v", detail.Task)
	}
	otherWorkspace := link
	otherWorkspace.WorkspaceID = ws2
	data, _ := projects.LoadProjectsData(rt)
	dir := t.TempDir()
	data.AddWorktree(projects.Worktree{ID: "wt1", ProjectID: "p1", Name: "a", Path: dir, OrbitTask: &link})
	data.AddWorktree(projects.Worktree{ID: "wt2", ProjectID: "p1", Name: "b", Path: dir, OrbitTask: &otherWorkspace})
	if err := projects.SaveProjectsData(rt, data); err != nil {
		t.Fatal(err)
	}
	taskFetches = 0

	got := ContextPaths(rt, "s1", "wt1")
	if len(got) != 1 {
		t.Fatalf("paths = %v", got)
	}
	content, _ := os.ReadFile(got[0])
	if !strings.HasPrefix(string(content), "# Orbit Task ENG-7: Task ENG-7") {
		t.Fatalf("content = %q", content)
	}
	if loaded, _ := ListLoadedTaskContexts(rt, "s1", ptr("wt1"), "p1"); len(loaded) != 1 || taskFetches != 1 {
		t.Fatalf("loaded = %+v, task fetches = %d", loaded, taskFetches)
	}

	if got := ContextPaths(rt, "s2", "wt2"); len(got) != 0 {
		t.Fatalf("other workspace paths = %v", got)
	}
}
