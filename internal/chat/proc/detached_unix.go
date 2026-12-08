//go:build unix

package proc

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/coollabsio/jean/internal/platform"
)

func detach(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}

// SpawnDetachedClaude starts the Claude CLI detached from Jean, with
// inputFile piped to its stdin and stdout+stderr appended to outputFile.
// Claude --print accepts stdin only from a pipe, not a file, so a detached
// `cat inputFile` feeds the pipe; it keeps feeding if Jean quits first. env
// ("KEY=VALUE") applies to Claude only. It returns Claude's pid.
func SpawnDetachedClaude(cliPath string, args []string, inputFile, outputFile, workingDir string, env []string) (int, error) {
	if err := ensureWorkingDir(workingDir, claudeWorkingDirHint); err != nil {
		return 0, err
	}
	out, err := spawnOpenLog(outputFile)
	if err != nil {
		return 0, fmt.Errorf("Failed to open output file: %w", err)
	}
	defer out.Close()
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return 0, fmt.Errorf("Failed to create stdin pipe: %w", err)
	}
	defer stdinR.Close()
	defer stdinW.Close()

	claude := detachedCommand(cliPath, args, workingDir, env)
	claude.Stdin, claude.Stdout, claude.Stderr = stdinR, out, out
	pid, err := startDetached(claude)
	if err != nil {
		return 0, err
	}
	feeder := detachedCommand("cat", []string{inputFile}, workingDir, nil)
	feeder.Stdout = stdinW
	if _, err := startDetached(feeder); err != nil {
		_ = platform.KillProcess(pid)
		return 0, fmt.Errorf("Failed to feed Claude CLI input: %w", err)
	}
	return pid, nil
}
