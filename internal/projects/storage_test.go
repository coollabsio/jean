package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func testData(projectID string) *ProjectsData {
	return &ProjectsData{Projects: []Project{{ID: projectID, Name: projectID, DefaultBranch: "main", AddedAt: 1}}}
}

func readProjects(t *testing.T, path string) *ProjectsData {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := parseProjectsBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestSanitizeDirectoryName(t *testing.T) {
	for in, want := range map[string]string{
		"my-project": "my-project", "my project": "my-project", "my/project": "my-project",
		"my_project": "my_project", "MyProject123": "MyProject123", "café.app": "café-app",
	} {
		if got := SanitizeDirectoryName(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestSanitizeFolderName(t *testing.T) {
	cases := map[string]string{
		"simple":          "simple",
		"feat/worktree-1": "feat_worktree-1",
		"feat/sub/branch": "feat_sub_branch",
		"feat.ext":        "feat_ext",
		"..":              "__",
		"":                "",
		"-leading-hyphen": "-leading-hyphen",
		"café":            "café",
		"a b\tc":          "a_b_c",
		"back\\slash":     "back_slash",
		"../../etc":       "______etc",
	}
	for in, want := range cases {
		if got := SanitizeFolderName(in); got != want {
			t.Errorf("SanitizeFolderName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProjectWorktreesDirAppendsSanitizedProjectName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	got, err := ProjectWorktreesDir("my app", "")
	if err != nil || got != filepath.Join(home, "jean", "my-app") {
		t.Fatalf("default base: got %q, %v", got, err)
	}
	custom := t.TempDir()
	got, err = ProjectWorktreesDir("my app", custom)
	if err != nil || got != filepath.Join(custom, "my-app") {
		t.Fatalf("custom base: got %q, %v", got, err)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Fatal("directory not created")
	}
}

func TestDurableWriteReplacesFileWithoutLeavingTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "projects.json")
	if err := writeFileDurably(path, []byte(`{"version":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := writeFileDurably(path, []byte(`{"version":2}`)); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"version":2}` {
		t.Fatalf("got %s", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover files: %v", entries)
	}
}

func TestSaveRotatesPreviousDataIntoRecoverableBackups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects.json")
	for _, id := range []string{"first", "second", "third"} {
		if err := saveProjectsDataFile(path, testData(id)); err != nil {
			t.Fatal(err)
		}
	}
	if readProjects(t, path+".bak").FindProject("second") == nil {
		t.Error(".bak should hold the second save")
	}
	if readProjects(t, path+".bak.1").FindProject("first") == nil {
		t.Error(".bak.1 should hold the first save")
	}
}

func TestCorruptPrimaryIsQuarantinedAndRestoredFromBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "projects.json")
	saveProjectsDataFile(path, testData("first"))
	saveProjectsDataFile(path, testData("second"))
	os.WriteFile(path, make([]byte, 128), 0o644)

	recovered, err := loadProjectsFileWithRecovery(path)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.FindProject("first") == nil || recovered.FindProject("second") != nil {
		t.Fatalf("recovered the wrong generation: %+v", recovered.Projects)
	}
	readProjects(t, path) // primary restored and valid
	entries, _ := os.ReadDir(dir)
	quarantined := false
	for _, e := range entries {
		quarantined = quarantined || strings.HasPrefix(e.Name(), "projects.json.corrupt-")
	}
	if !quarantined {
		t.Fatal("corrupt primary not preserved")
	}
}

func TestInterruptedTempFileIsARecoverySource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "projects.json")
	// Every Jean version names its temp files projects.json.tmp-<uuid>.
	os.WriteFile(path+".tmp-0b9d5b8e-0000-4000-8000-000000000000", []byte(`{"projects":[{"id":"tmp","name":"t","path":"","default_branch":"main","added_at":1}],"worktrees":[]}`), 0o644)

	data, err := loadProjectsFileWithRecovery(path)
	if err != nil || data.FindProject("tmp") == nil {
		t.Fatalf("got %+v, %v", data, err)
	}
}

func TestCorruptPrimaryWithoutValidRecoverySourceReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects.json")
	os.WriteFile(path, make([]byte, 128), 0o644)

	_, err := loadProjectsFileWithRecovery(path)
	if err == nil || !strings.Contains(err.Error(), "Projects data is corrupt") {
		t.Fatalf("got %v", err)
	}
	if got, _ := os.ReadFile(path); len(got) != 128 || got[0] != 0 {
		t.Fatal("original primary must be left untouched")
	}
}

func TestMissingPrimaryWithOnlyInvalidRecoverySourcesReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "projects.json")
	os.WriteFile(path+".bak", make([]byte, 128), 0o644)

	_, err := loadProjectsFileWithRecovery(path)
	if err == nil || !strings.Contains(err.Error(), "No valid backup could be recovered") {
		t.Fatalf("got %v", err)
	}
	if platform.Exists(path) {
		t.Fatal("primary must not be created")
	}
}

func TestMissingFileLoadsEmpty(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	data, err := LoadProjectsData(rt)
	if err != nil || len(data.Projects) != 0 || len(data.Worktrees) != 0 {
		t.Fatalf("got %+v, %v", data, err)
	}
}

func TestLoadDropsOrphanedWorktreesAndRecreatesBaseSessions(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	repo := t.TempDir()
	recent := core.NowSecs()
	save := &ProjectsData{
		Projects: []Project{{ID: "p", Name: "p", Path: repo, DefaultBranch: "main"}},
		Worktrees: []Worktree{
			{ID: "orphan", ProjectID: "p", Path: "/nonexistent/old", CreatedAt: 1},
			{ID: "creating", ProjectID: "p", Path: "/nonexistent/new", CreatedAt: recent},
			{ID: "live", ProjectID: "p", Path: repo, CreatedAt: 1},
		},
	}
	raw, _ := marshalJSON(save, "  ")
	// An older Jean wrote the single "label" field, which Go never writes.
	raw = []byte(strings.Replace(string(raw), `"id": "live",`, `"id": "live", "label": {"name": "Legacy", "color": "#000"},`, 1))
	if err := os.WriteFile(filepath.Join(rt.DataDir, "projects.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	var restored []AddedBase
	SetBaseSessionRestorer(func(_ *core.Runtime, projectID, worktreeID string) error {
		restored = append(restored, AddedBase{projectID, worktreeID})
		return nil
	})
	t.Cleanup(func() { SetBaseSessionRestorer(nil) })

	data, err := LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	if data.FindWorktree("orphan") != nil || data.FindWorktree("creating") == nil {
		t.Fatal("orphan must go, a worktree created in the last 5 minutes must stay")
	}
	if live := data.FindWorktree("live"); len(live.Labels) != 1 || live.Labels[0].Name != "Legacy" {
		t.Fatal("legacy label not normalized on load")
	}
	base := data.FindBaseSession("p")
	if base == nil || len(restored) != 1 || restored[0] != (AddedBase{"p", base.ID}) {
		t.Fatalf("base %+v, restored %+v", base, restored)
	}

	// The cleanup was saved: a second load changes nothing.
	again, _ := LoadProjectsData(rt)
	if len(again.Worktrees) != len(data.Worktrees) || again.FindBaseSession("p").ID != base.ID || len(restored) != 1 {
		t.Fatal("second load must be a no-op")
	}
}

// Concurrent UpdateProjectsData calls must not drop each other's changes.
func TestUpdateProjectsDataKeepsConcurrentChanges(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	if err := SaveProjectsData(rt, testData("p")); err != nil {
		t.Fatal(err)
	}
	const n = 20
	errs := make(chan error, n)
	for i := range n {
		go func() {
			errs <- UpdateProjectsData(rt, func(d *ProjectsData) error {
				d.AddWorktree(Worktree{ID: fmt.Sprintf("w%d", i), ProjectID: "p", Path: t.TempDir(), CreatedAt: 1})
				return nil
			})
		}()
	}
	for range n {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Worktrees) != n {
		t.Fatalf("got %d worktrees, want %d", len(data.Worktrees), n)
	}
}

// A failing fn saves nothing.
func TestUpdateProjectsDataErrorSavesNothing(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	if err := SaveProjectsData(rt, testData("p")); err != nil {
		t.Fatal(err)
	}
	err := UpdateProjectsData(rt, func(d *ProjectsData) error {
		d.FindProject("p").Name = "changed"
		return errors.New("stop")
	})
	if err == nil {
		t.Fatal("want error")
	}
	data, _ := LoadProjectsData(rt)
	if data.FindProject("p").Name != "p" {
		t.Fatal("fn error must not save")
	}
}
