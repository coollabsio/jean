package proc

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
)

// Detached spawns start a backend CLI (or Jean itself as a helper host) so
// it survives Jean quitting. The process writes to a run log that Jean tails
// with NdjsonTailer. Each spawn returns the pid; register it with
// registry.RegisterDetachedProcess and check it with platform.IsProcessAlive.
//
// On Unix the child gets its own session (setsid), so neither a terminal
// hangup nor a signal to Jean's process group reaches it, and pgid == pid so
// platform.KillProcessTree reaps its children. On Windows it gets
// CREATE_NEW_PROCESS_GROUP|CREATE_NO_WINDOW. A goroutine waits on every
// child, so an exited child does not stay a zombie that IsProcessAlive would
// report as running while Jean runs.

// SpawnDetachedProcess starts program with args in workingDir, detached from
// Jean. stdin is the null device; stdout and stderr are appended to logFile
// (created when missing). env holds extra "KEY=VALUE" entries on top of
// Jean's environment; values go through the environment, not argv, so they
// stay out of `ps`. It returns the pid.
func SpawnDetachedProcess(program string, args []string, logFile, workingDir string, env []string) (int, error) {
	if err := ensureWorkingDir(workingDir, ""); err != nil {
		return 0, err
	}
	out, err := spawnOpenLog(logFile)
	if err != nil {
		return 0, fmt.Errorf("Failed to open log file: %w", err)
	}
	defer out.Close()
	cmd := detachedCommand(program, args, workingDir, env)
	cmd.Stdout, cmd.Stderr = out, out
	return startDetached(cmd)
}

// detachedCommand is SilentCommand plus the OS's detach attributes.
func detachedCommand(program string, args []string, dir string, env []string) *exec.Cmd {
	cmd := platform.SilentCommand(program, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	detach(cmd)
	return cmd
}

// startDetached starts cmd and reaps it in the background.
func startDetached(cmd *exec.Cmd) (int, error) {
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("Failed to spawn detached process: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

// HostExecutable is the path of Jean's own binary, for relaunching it as a
// detached helper host (--jean-pi-rpc-host, --jean-claude-host, ...). On
// Linux os.Executable already drops the " (deleted)" suffix /proc reports
// after a self-update replaced the binary, so the new binary is launched.
func HostExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("Failed to get Jean executable: %w", err)
	}
	return exe, nil
}

// spawnOpenLog opens a log file for appending a detached child's output,
// creating it like the shell's `>>` redirection does.
func spawnOpenLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
}

func ensureWorkingDir(dir, hint string) error {
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("Working directory does not exist: %s%s", dir, hint)
	}
	return nil
}

const claudeWorkingDirHint = ". The worktree may still be initializing."

// buildWSLClaudeScript builds the shell program fed to `wsl.exe -- sh -s`
// (through stdin, so wsl.exe never re-parses it) that launches Claude so it
// outlives the wsl.exe invocation.
//
// A plain backgrounded child is SIGHUP-reaped when the launcher's session
// tears down as wsl.exe exits. `setsid` gives Claude its own session with no
// controlling terminal, so it survives; wslhost.exe then adopts it. The inner
// session records its own pid (`echo $$`, the session-leader shell, never
// `$!` of setsid) to pidPath and runs `cat input | claude` under it, so
// KillProcessTree reaps the whole pipeline. Claude --print needs a pipe on
// stdin, not `< file`. The outer launcher waits up to 2s for the pid file,
// prints the pid for Jean, then exits.
func buildWSLClaudeScript(cliPath string, args []string, inputPath, outputPath, pidPath string, env []string) string {
	q := platform.ShellEscape
	var inner strings.Builder
	fmt.Fprintf(&inner, "echo $$ > %s; cat %s | ", q(pidPath), q(inputPath))
	if len(env) > 0 {
		inner.WriteString("env ")
		for i, kv := range env {
			key, value, _ := strings.Cut(kv, "=")
			if i > 0 {
				inner.WriteByte(' ')
			}
			inner.WriteString(key + "=" + q(value))
		}
		inner.WriteByte(' ')
	}
	inner.WriteString(q(cliPath))
	for _, arg := range args {
		inner.WriteString(" " + q(arg))
	}
	fmt.Fprintf(&inner, " >> %s 2>&1", q(outputPath))

	pid := q(pidPath)
	return fmt.Sprintf("setsid sh -c %s </dev/null &\n"+
		"i=0; while [ ! -s %s ] && [ $i -lt 40 ]; do sleep 0.05; i=$((i+1)); done\n"+
		"cat %s\n", q(inner.String()), pid, pid)
}
