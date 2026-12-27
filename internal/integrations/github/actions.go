package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// GitHub Actions workflow runs.

// WorkflowRun is one entry of `gh run list`.
type WorkflowRun struct {
	DatabaseID   uint64  `json:"databaseId"`
	Name         string  `json:"name"`
	DisplayTitle string  `json:"displayTitle"`
	Status       string  `json:"status"`
	Conclusion   *string `json:"conclusion"`
	Event        string  `json:"event"`
	HeadBranch   string  `json:"headBranch"`
	CreatedAt    string  `json:"createdAt"`
	URL          string  `json:"url"`
	WorkflowName string  `json:"workflowName"`
}

// WorkflowRunsResult is the runs plus the badge count of failing workflows.
type WorkflowRunsResult struct {
	Runs        []WorkflowRun `json:"runs"`
	FailedCount uint32        `json:"failedCount"`
}

// countFailedWorkflows counts workflows whose latest run failed. gh lists
// runs newest first, so the first run of each workflow is its latest.
func countFailedWorkflows(runs []WorkflowRun) uint32 {
	seen := map[string]bool{}
	var failed uint32
	for _, run := range runs {
		if seen[run.WorkflowName] {
			continue
		}
		seen[run.WorkflowName] = true
		if run.Conclusion != nil && (*run.Conclusion == "failure" || *run.Conclusion == "startup_failure") {
			failed++
		}
	}
	return failed
}

// ListWorkflowRuns returns the 100 latest runs,
// optionally for one branch. Projects on other forges get an empty result.
func ListWorkflowRuns(rt *core.Runtime, projectPath string, branch *string) (WorkflowRunsResult, error) {
	if ForgeFor(projectPath) != nil {
		return WorkflowRunsResult{Runs: []WorkflowRun{}}, nil
	}
	args := []string{"run", "list", "--json", "databaseId,name,displayTitle,status,conclusion,event,headBranch,createdAt,url,workflowName", "-L", "100"}
	if branch != nil {
		args = append(args, "--branch", *branch)
	}
	out, err := runGh(rt, projectPath, "gh run list", args...)
	if err != nil {
		return WorkflowRunsResult{}, err
	}
	if !out.ok {
		switch {
		case strings.Contains(out.stderr, "gh auth login") || strings.Contains(out.stderr, "authentication"):
			return WorkflowRunsResult{}, errors.New(errGhNotAuthenticated)
		case strings.Contains(out.stderr, "not a git repository"):
			return WorkflowRunsResult{}, errors.New("Not a git repository")
		case strings.Contains(out.stderr, "Could not resolve"):
			return WorkflowRunsResult{}, errors.New("Could not resolve repository. Is this a GitHub repository?")
		}
		return WorkflowRunsResult{}, fmt.Errorf("gh run list failed: %s", out.stderr)
	}
	var runs []WorkflowRun
	if err := json.Unmarshal([]byte(out.stdout), &runs); err != nil {
		return WorkflowRunsResult{}, fmt.Errorf("Failed to parse gh response: %v", err)
	}
	runs = nonNil(runs)
	return WorkflowRunsResult{Runs: runs, FailedCount: countFailedWorkflows(runs)}, nil
}

// CancelWorkflowRun requests the cancellation of a run. GitHub stops the jobs
// some seconds later.
func CancelWorkflowRun(rt *core.Runtime, projectPath string, runID uint64) error {
	return changeWorkflowRun(rt, projectPath, "cancel", runID)
}

// RerunWorkflowRun starts a completed run again: every job, or only the failed
// jobs and the jobs that depend on them.
func RerunWorkflowRun(rt *core.Runtime, projectPath string, runID uint64, failedOnly bool) error {
	if failedOnly {
		return changeWorkflowRun(rt, projectPath, "rerun", runID, "--failed")
	}
	return changeWorkflowRun(rt, projectPath, "rerun", runID)
}

func changeWorkflowRun(rt *core.Runtime, projectPath, action string, runID uint64, flags ...string) error {
	if ForgeFor(projectPath) != nil {
		return errors.New("Workflow runs are only available for GitHub projects.")
	}
	what := "gh run " + action
	args := append([]string{"run", action, strconv.FormatUint(runID, 10)}, flags...)
	out, err := runGh(rt, projectPath, what, args...)
	if err != nil {
		return err
	}
	if !out.ok {
		return listError(strings.TrimSpace(out.stderr), what)
	}
	return nil
}
