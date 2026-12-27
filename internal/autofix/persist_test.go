package autofix

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

func TestSavedStateSurvivesARestartWithoutDeletedProjects(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	saveProjects(t, rt, &projects.ProjectsData{Projects: []projects.Project{testProject("p", nil, false)}})
	s := newState()
	for range maxAttempts {
		s.recordIssueFailure("p", 7, "no disk space")
	}
	s.recordProjectError("p", "gh failed")
	s.recordIssueFailure("deleted", 1, "x")
	s.save(rt)

	s = newState()
	s.load(rt)
	st := s.status("p")
	if len(st.FailedIssues) != 1 || !st.FailedIssues[0].GaveUp || st.FailedIssues[0].Error != "no disk space" {
		t.Fatalf("failed issues: %+v", st.FailedIssues)
	}
	if st.LastError == nil || st.LastError.Message != "gh failed" {
		t.Fatalf("last error: %+v", st.LastError)
	}
	if len(st.Activity) != 4 || st.Activity[0].Message != "gh failed" || *st.Activity[1].IssueNumber != 7 {
		t.Fatalf("activity: %+v", st.Activity)
	}
	if s.projects["deleted"] != nil {
		t.Fatal("kept the state of a deleted project")
	}

	// A retry is saved too.
	s.clearFailures("p")
	s.save(rt)
	s = newState()
	s.load(rt)
	if st := s.status("p"); len(st.FailedIssues) != 0 || st.LastError != nil {
		t.Fatalf("after a retry: %+v", st)
	}
}

func TestStartsEmptyWithADamagedStateFile(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rt.DataDir, stateFileName)
	if err := os.WriteFile(path, []byte(`{"projects":`), 0o644); err != nil {
		t.Fatal(err)
	}
	s := newState()
	s.load(rt)
	if len(s.projects) != 0 {
		t.Fatalf("projects: %v", s.projects)
	}
}
