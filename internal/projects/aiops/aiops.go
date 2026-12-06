// Package aiops ports the AI operations of jean-core/src/projects/commands.rs:
// PR creation with AI content, commits with AI messages and their job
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
	// status is Rust's ExitStatus display ("exit status: 1").
	status string
}

// runProcess runs cmd with stdin and collects its output. err is set only
// when the process could not run (Rust's `.output()` Err); a non-zero exit
// is ok=false. Tests may replace it.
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

// exitStatus renders a finished process like Rust's ExitStatus Display.
func exitStatus(state *os.ProcessState) string {
	if state == nil {
		return ""
	}
	if code := state.ExitCode(); code >= 0 {
		return fmt.Sprintf("exit status: %d", code)
	}
	return "signal: " + strings.TrimPrefix(state.String(), "signal: ")
}

// gitCmd is wsl_aware_command("git", Some(dir)).
func gitCmd(dir string, args ...string) *exec.Cmd {
	return platform.WSLAwareCommand("git", dir, args...)
}

// runGit runs git in dir.
func runGit(dir string, args ...string) (procResult, error) {
	return runProcess(gitCmd(dir, args...), "")
}

// ghCmd is commands.rs gh_command(resolve_gh_binary(app), dir).
func ghCmd(rt *core.Runtime, dir string, args ...string) *exec.Cmd {
	return platform.ResolvedCLICommand(gh.ResolveBinary(rt), dir, args...)
}

// runGh runs gh in dir.
func runGh(rt *core.Runtime, dir string, args ...string) (procResult, error) {
	return runProcess(ghCmd(rt, dir, args...), "")
}

// readPreferences is load_preferences_sync(app).unwrap_or_default().
func readPreferences(rt *core.Runtime) preferences.AppPreferences {
	p, err := preferences.Read(rt)
	if err != nil {
		return preferences.Default()
	}
	return p
}

// magicBackendPref returns a per-operation backend preference ("" for none).
func magicBackendPref(rt *core.Runtime, pick func(preferences.MagicPromptBackends) *string) string {
	return deref(pick(readPreferences(rt).MagicPromptBackends))
}
