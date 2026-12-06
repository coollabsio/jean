package cliupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Output is the run_cli_path_update result (snake_case, like Rust's
// CliPathUpdateOutput). ExitCode is null when the process died from a signal.
type Output struct {
	Success  bool   `json:"success"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode *int   `json:"exit_code"`
}

var allowedCLITypes = []string{
	"claude", "codex", "opencode", "gh", "glab", "coderabbit", "pi", "commandcode", "grok", "devin",
}

var allowedCommands = []string{
	"brew", "npm", "bun", "winget", "scoop", "choco",
	"claude", "opencode", "coderabbit", "pi", "cmd", "command-code", "grok", "devin",
}

// updateCommandTimeout bounds a stuck updater so the UI spinner cannot hang
// forever. A real download finishes well inside it.
var updateCommandTimeout = 5 * time.Minute

func init() {
	core.Register("run_cli_path_update", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		var present map[string]json.RawMessage
		_ = json.Unmarshal(raw, &present)
		for _, key := range []string{"command", "args", "cli_type"} {
			if v, ok := present[core.SnakeToCamel(key)]; !ok || string(v) == "null" {
				return nil, fmt.Errorf("Missing field: %s", key)
			}
		}
		var a struct {
			Command string   `json:"command"`
			Args    []string `json:"args"`
			CLIType string   `json:"cliType"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, fmt.Errorf("Invalid arguments for run_cli_path_update: %w", err)
		}
		return RunCLIPathUpdate(ctx, a.Command, a.Args, a.CLIType)
	})
}

// allowlistKey reduces command to the name matched against allowedCommands:
// the basename, minus an .exe/.cmd/.bat launcher extension. Windows hands
// npm-installed CLIs over as .cmd shims (issue #675); anything else keeps
// its extension, so rm.cmd or npm.ps1 never match an updater.
func allowlistKey(command string) string {
	name := filepath.Base(command) // per-OS separators, like Rust's Path::file_name
	ext := filepath.Ext(name)
	if ext == name {
		return name // ".cmd" alone has no extension in Rust's Path::extension
	}
	for _, launcher := range []string{".exe", ".cmd", ".bat"} {
		if strings.EqualFold(ext, launcher) {
			return strings.TrimSuffix(name, ext)
		}
	}
	return name
}

// RunCLIPathUpdate runs a CLI update command silently and returns its output.
// command must be an allowlisted package manager or self-updating CLI, and no
// chat session may be running. Mirrors run_cli_path_update.
func RunCLIPathUpdate(ctx context.Context, command string, args []string, cliType string) (Output, error) {
	if !slices.Contains(allowedCLITypes, cliType) {
		return Output{}, fmt.Errorf("Unknown CLI type: %s", cliType)
	}
	// Checked against the caller's value, never against what PATH resolution turns it into.
	if !slices.Contains(allowedCommands, allowlistKey(command)) {
		return Output{}, fmt.Errorf("Disallowed update command: %s", command)
	}
	if running := registry.RunningSessions(); len(running) > 0 {
		verb := "sessions are"
		if len(running) == 1 {
			verb = "session is"
		}
		return Output{}, fmt.Errorf("Cannot update %s CLI while %d %s running. Please stop all active sessions first.", cliType, len(running), verb)
	}

	out, err := runUpdateCommand(ctx, command, args)
	if err != nil {
		return Output{}, err
	}
	if out.Success {
		return out, nil
	}
	detail := strings.TrimSpace(out.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(out.Stdout)
	}
	if detail == "" {
		code := -1
		if out.ExitCode != nil {
			code = *out.ExitCode
		}
		detail = fmt.Sprintf("exit code %d", code)
	}
	return Output{}, fmt.Errorf("Update failed: %s", detail)
}

// runUpdateCommand captures output in temp files, not pipes. Windows
// self-updaters often spawn a detached helper that inherits the output
// handles; with pipes, Wait would block until that helper exits. Files have
// no EOF dependency, and the timeout bounds a truly stuck command.
func runUpdateCommand(ctx context.Context, command string, args []string) (Output, error) {
	stdout, err := os.CreateTemp("", "jean-cli-update-stdout-")
	if err != nil {
		return Output{}, fmt.Errorf("Failed to create stdout file: %v", err)
	}
	defer removeTemp(stdout)
	stderr, err := os.CreateTemp("", "jean-cli-update-stderr-")
	if err != nil {
		return Output{}, fmt.Errorf("Failed to create stderr file: %v", err)
	}
	defer removeTemp(stderr)

	cmd := platform.PathToolCommand(command, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return Output{}, fmt.Errorf("Failed to spawn update command '%s': %v", command, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(updateCommandTimeout)
	defer timer.Stop()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-timer.C:
		killTimedOut(cmd)
		<-done
		return Output{}, fmt.Errorf("Update command '%s' timed out after %d seconds", command, int(updateCommandTimeout.Seconds()))
	case <-ctx.Done():
		killTimedOut(cmd)
		<-done
		return Output{}, ctx.Err()
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return Output{}, fmt.Errorf("Failed to poll update command '%s': %v", command, waitErr)
	}

	outBytes, _ := os.ReadFile(stdout.Name())
	errBytes, _ := os.ReadFile(stderr.Name())
	var code *int
	if c := cmd.ProcessState.ExitCode(); c >= 0 {
		code = &c
	}
	return Output{
		Success:  cmd.ProcessState.Success(),
		Stdout:   strings.ToValidUTF8(string(outBytes), "�"),
		Stderr:   strings.ToValidUTF8(string(errBytes), "�"),
		ExitCode: code,
	}, nil
}

func killTimedOut(cmd *exec.Cmd) {
	// A Windows shim can leave descendants behind.
	if runtime.GOOS == "windows" {
		_ = platform.KillProcessTree(cmd.Process.Pid)
	}
	_ = cmd.Process.Kill()
}

func removeTemp(f *os.File) {
	_ = f.Close()
	_ = os.Remove(f.Name())
}
