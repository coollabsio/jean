package proc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/coollabsio/jean/internal/platform"
)

// detach keeps CREATE_NO_WINDOW and adds CREATE_NEW_PROCESS_GROUP, so a
// console Ctrl+C to Jean does not reach the child. DETACHED_PROCESS is not
// used: a console child of a console-less process opens a visible window for
// every console grandchild it starts (node behind an npm .cmd shim), and it
// makes Windows ignore CREATE_NO_WINDOW.
func detach(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW
}

// SpawnDetachedClaude starts the Claude CLI detached from Jean, with
// inputFile written to its stdin and stdout+stderr appended to outputFile
// (which must exist). In WSL mode it runs Claude inside the distro through
// wsl.exe in its own session (see buildWSLClaudeScript) and returns the
// WSL-internal pid.
func SpawnDetachedClaude(cliPath string, args []string, inputFile, outputFile, workingDir string, env []string) (int, error) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		return spawnWSLClaude(wsl.Distro, cliPath, args, inputFile, outputFile, workingDir, env)
	}
	out, err := os.OpenFile(outputFile, os.O_WRONLY|os.O_APPEND, 0)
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

	cmd := detachedCommand(cliPath, args, workingDir, env)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdinR, out, out
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("Failed to spawn Claude CLI: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	pid := cmd.Process.Pid

	input, err := os.ReadFile(inputFile)
	if err != nil {
		return 0, fmt.Errorf("Failed to read input file: %w", err)
	}
	if _, err := stdinW.Write(input); err != nil {
		return 0, fmt.Errorf("Failed to write to stdin: %w", err)
	}
	return pid, nil
}

func spawnWSLClaude(distro, cliPath string, args []string, inputFile, outputFile, workingDir string, env []string) (int, error) {
	unixCwd := platform.WinToWSLPath(workingDir)
	// A Unix absolute path is a Jean-managed install inside the distro; any
	// other path is a bare tool name looked up on the distro's $PATH.
	cliName := cliPath
	if !strings.HasPrefix(cliPath, "/") {
		base := filepath.Base(cliPath)
		if cliName = strings.TrimSuffix(base, filepath.Ext(base)); cliName == "" {
			cliName = "claude"
		}
	}
	// The detached session writes its pid to a sibling file both sides can
	// see. Clear a stale one so a failed spawn cannot return an old pid.
	pidFile := strings.TrimSuffix(outputFile, filepath.Ext(outputFile)) + ".pid"
	_ = os.Remove(pidFile)
	script := buildWSLClaudeScript(cliName, platform.WSLifyPathArgs(args),
		platform.WinToWSLPath(inputFile), platform.WinToWSLPath(outputFile),
		platform.WinToWSLPath(pidFile), env)

	launcherErr, err := spawnOpenLog(outputFile)
	if err != nil {
		return 0, fmt.Errorf("Failed to open WSL output file: %w", err)
	}
	defer launcherErr.Close()

	cmd := detachedCommand("wsl.exe", []string{"-d", distro, "--cd", unixCwd, "--", "sh", "-s"}, "", nil)
	cmd.Stderr = launcherErr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, fmt.Errorf("Failed to spawn WSL shell: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("Failed to spawn WSL shell: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("Failed to spawn WSL shell: %w", err)
	}
	fail := func(err error) (int, error) {
		platform.KillAndReap(cmd)
		_ = os.Remove(pidFile)
		return 0, err
	}
	_, err = io.WriteString(stdin, script)
	stdin.Close()
	if err != nil {
		return fail(fmt.Errorf("Failed to write WSL launch command: %w", err))
	}

	// The launcher prints Claude's session pid once the session is up.
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fail(fmt.Errorf("Failed to read WSL PID: %w", err))
	}
	pidStr := strings.TrimSpace(line)
	pid, err := strconv.ParseUint(pidStr, 10, 32)
	if err != nil {
		// No pid: the session never came up (for example the working
		// directory could not be entered).
		return fail(fmt.Errorf("Failed to parse WSL PID '%s': %w", pidStr, err))
	}
	// `kill -0 0` targets the process group and reports success, so pid 0
	// must never reach recovery state.
	if pid == 0 {
		return fail(errors.New("WSL spawn produced no process (pid 0) — the working directory may not exist inside the distro."))
	}
	_ = os.Remove(pidFile)

	// Claude runs in its own session and no longer needs wsl.exe. A non-zero
	// launcher exit after a valid pid is not fatal: Claude may already run
	// under wslhost.exe.
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			log.Printf("WSL launcher exited with status %v after reporting pid %d", exitErr, pid)
		} else {
			log.Printf("Failed to wait for WSL launcher: %v", err)
		}
	}
	return int(pid), nil
}
