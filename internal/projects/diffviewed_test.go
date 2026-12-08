package projects

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

func TestViewedStoreRoundtripSetsAndClearsMarks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diff-viewed", "wt-1.json")
	if len(gsLoadViewedMap(path)) != 0 {
		t.Fatal("missing file is empty")
	}
	for _, step := range []struct {
		file, hash string
		viewed     bool
	}{{"src/a.rs", "h1", true}, {"src/b.rs", "h2", true}, {"src/a.rs", "h3", true}, {"src/b.rs", "", false}} {
		if err := gsUpdateViewedMap(path, step.file, step.hash, step.viewed); err != nil {
			t.Fatal(err)
		}
	}
	if got := gsLoadViewedMap(path); !reflect.DeepEqual(got, map[string]string{"src/a.rs": "h3"}) {
		t.Fatalf("got %v", got)
	}
}

func TestDiffViewedCommands(t *testing.T) {
	h := newHarness(t)
	h.mustCall("set_diff_file_viewed", `{"worktreeId":"w/1","diffType":"uncommitted","path":"a.go","hash":"h1","viewed":true}`)
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{`cache:invalidate {"keys":["diff-viewed"]}`}) {
		t.Fatalf("events %v", ev)
	}
	// The id is sanitized into the file name.
	if b, err := os.ReadFile(filepath.Join(h.rt.DataDir, "diff-viewed", "w_1.json")); err != nil || string(b) != `{"a.go":"h1"}` {
		t.Fatalf("store %s %v", b, err)
	}
	if out := h.mustCall("get_diff_viewed_files", `{"worktreeId":"w/1","diffType":"branch"}`); out != `{"local":{"a.go":"h1"},"github":null}` {
		t.Fatalf("got %s", out)
	}
	if _, err := h.call("set_diff_file_viewed", `{"worktreeId":"w","diffType":"branch","path":"a","hash":"h"}`); err == nil || err.Error() != "Missing field: viewed" {
		t.Fatalf("got %v", err)
	}
	if _, err := h.call("get_diff_viewed_files", `{"worktreeId":"w"}`); err == nil || err.Error() != "Missing field: diff_type" {
		t.Fatalf("got %v", err)
	}
}

func TestDiffViewedUsesGitHubHooksForLinkedBranchDiffs(t *testing.T) {
	h := newHarness(t)
	pr := uint32(7)
	gsSeedWorktree(h, "/repo", t.TempDir(), func(w *Worktree) { w.PRNumber = &pr })

	var synced []string
	FetchPRViewedFiles = func(_ *core.Runtime, projectPath string, n uint32) ([]GithubFileViewedState, error) {
		return []GithubFileViewedState{{Path: projectPath, State: "VIEWED"}}, nil
	}
	SetPRFileViewed = func(_ *core.Runtime, projectPath string, n uint32, path string, viewed bool) error {
		synced = append(synced, path)
		if path == "fail" {
			return errors.New("boom")
		}
		return nil
	}
	t.Cleanup(func() { FetchPRViewedFiles, SetPRFileViewed = nil, nil })

	if out := h.mustCall("get_diff_viewed_files", `{"worktreeId":"w1","diffType":"branch"}`); out != `{"local":{},"github":[{"path":"/repo","state":"VIEWED"}]}` {
		t.Fatalf("got %s", out)
	}
	if out := h.mustCall("get_diff_viewed_files", `{"worktreeId":"w1","diffType":"uncommitted"}`); out != `{"local":{},"github":null}` {
		t.Fatalf("got %s", out)
	}
	if out := h.mustCall("set_diff_file_viewed", `{"worktreeId":"w1","diffType":"branch","path":"a","hash":"h","viewed":true}`); out != `{"githubSynced":true}` {
		t.Fatalf("got %s", out)
	}
	if out := h.mustCall("set_diff_file_viewed", `{"worktreeId":"w1","diffType":"branch","path":"fail","hash":"h","viewed":true}`); out != `{"githubSynced":false}` {
		t.Fatalf("got %s", out)
	}
	h.mustCall("set_diff_file_viewed", `{"worktreeId":"w1","diffType":"uncommitted","path":"b","hash":"h","viewed":true}`)
	if !reflect.DeepEqual(synced, []string{"a", "fail"}) {
		t.Fatalf("synced %v", synced)
	}
}
