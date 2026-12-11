// Package aiops holds the project AI operations: PR creation with AI
// content, commits with AI messages and their job
// registry, AI code review and its job registry (with the Codex review run),
// CodeRabbit reviews, GitHub releases and AI release notes. It also installs
// projects.GenerateMergeCommitMessage and projects.GenerateCheckpointRestoreJSON.
//
// See internal/chat/backend/doc.go for the owner and scope.
package aiops

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// procResult is a finished process: stdout, stderr (lossy UTF-8) and whether
// it exited 0.
type procResult struct {
	stdout, stderr string
	ok             bool
	// status is the exit status text ("exit status: 1").
	status string
}

// runProcess runs cmd with stdin and collects its output. err is set only
// when the process could not run; a non-zero exit is ok=false. Tests may
// replace it.
var runProcess = func(cmd *exec.Cmd, stdin string) (procResult, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the process exited 0; a child still held its pipes
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return procResult{}, err
	}
	return procResult{stdout: platform.Lossy(stdout.Bytes()), stderr: platform.Lossy(stderr.Bytes()), ok: err == nil, status: exitStatus(cmd.ProcessState)}, nil
}

// exitStatus renders a finished process as "exit status: <code>".
func exitStatus(state *os.ProcessState) string {
	if state == nil {
		return ""
	}
	if code := state.ExitCode(); code >= 0 {
		return fmt.Sprintf("exit status: %d", code)
	}
	return "signal: " + strings.TrimPrefix(state.String(), "signal: ")
}

// gitCmd is a git command in dir, run through WSL in WSL mode.
func gitCmd(dir string, args ...string) *exec.Cmd {
	return platform.WSLAwareCommand("git", dir, args...)
}

// runGit runs git in dir.
func runGit(dir string, args ...string) (procResult, error) {
	return runProcess(gitCmd(dir, args...), "")
}

// ghCmd runs the resolved gh binary in dir.
func ghCmd(rt *core.Runtime, dir string, args ...string) *exec.Cmd {
	return platform.ResolvedCLICommand(gh.ResolveBinary(rt), dir, args...)
}

// runGh runs gh in dir.
func runGh(rt *core.Runtime, dir string, args ...string) (procResult, error) {
	return runProcess(ghCmd(rt, dir, args...), "")
}

// readPreferences reads the preferences, or the defaults when that fails.
func readPreferences(rt *core.Runtime) preferences.AppPreferences {
	p, err := preferences.Read(rt)
	if err != nil {
		return preferences.Default()
	}
	return p
}

// readMagicPreferences is readPreferences with the magic prompt settings of
// the worktree's (or project's) overrides. Empty ids give the global ones.
func readMagicPreferences(rt *core.Runtime, worktreeID, projectID string) preferences.AppPreferences {
	p := readPreferences(rt)
	projects.ApplyEffectiveMagic(rt, &p, worktreeID, projectID)
	return p
}

// magicBackendPref returns a per-operation backend preference ("" for none).
func magicBackendPref(rt *core.Runtime, worktreeID, projectID string, pick func(preferences.MagicPromptBackends) *string) string {
	return deref(pick(readMagicPreferences(rt, worktreeID, projectID).MagicPromptBackends))
}

// projectIDForPath is the id of the project checked out at path ("" if none).
func projectIDForPath(rt *core.Runtime, path string) string {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return ""
	}
	for i := range data.Projects {
		if data.Projects[i].Path == path {
			return data.Projects[i].ID
		}
	}
	return ""
}
