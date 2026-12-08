package platform

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

const createNoWindow = 0x08000000

// stillActive is STILL_ACTIVE, the exit code of a running process.
const stillActive = 259

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
}

func startProcessGroup(*exec.Cmd) {}

func killProcessGroup(pid int) {
	_ = SilentCommand("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F").Run()
}

// wslKill runs `kill <signal> <target>` inside the configured WSL distro.
func wslKill(distro, signal, target string) error {
	return SilentCommand("wsl.exe", "-d", distro, "--", "kill", signal, target).Run()
}

// IsProcessAlive reports whether pid is running. In WSL mode pids are
// WSL-internal and are checked with `kill -0` inside the distro. pid 0 is
// never a spawned child; `kill -0 0` would always succeed in WSL.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	if wsl := GetWSLConfig(); wsl.Enabled {
		return wslKill(wsl.Distro, "-0", strconv.Itoa(pid)) == nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	var code uint32
	return windows.GetExitCodeProcess(handle, &code) == nil && code == stillActive
}

// KillProcess terminates pid (TerminateProcess, or `kill -9` inside WSL).
func KillProcess(pid int) error {
	if wsl := GetWSLConfig(); wsl.Enabled {
		if err := wslKill(wsl.Distro, "-9", strconv.Itoa(pid)); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return fmt.Errorf("WSL kill failed for PID %d", pid)
			}
			return fmt.Errorf("Failed to run wsl kill: %w", err)
		}
		return nil
	}
	handle, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("Failed to open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(handle)
	if err := windows.TerminateProcess(handle, 1); err != nil {
		return fmt.Errorf("Failed to terminate process %d: %w", pid, err)
	}
	return nil
}

// TerminateProcess sends SIGTERM inside WSL, or falls back to KillProcess
// (Windows has no SIGTERM).
func TerminateProcess(pid int) error {
	if wsl := GetWSLConfig(); wsl.Enabled {
		if err := wslKill(wsl.Distro, "-15", strconv.Itoa(pid)); err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return fmt.Errorf("WSL terminate failed for PID %d", pid)
			}
			return fmt.Errorf("Failed to run wsl kill: %w", err)
		}
		return nil
	}
	return KillProcess(pid)
}

// HasDescendantInOtherSession is always false on Windows (no sessions).
func HasDescendantInOtherSession(int) bool { return false }

// KillProcessTree kills pid and its children with `taskkill /T`, or the WSL
// process group with `kill -9 -<pid>` (falling back to the single process).
func KillProcessTree(pid int) error {
	if wsl := GetWSLConfig(); wsl.Enabled {
		err := wslKill(wsl.Distro, "-9", "-"+strconv.Itoa(pid))
		var exitErr *exec.ExitError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &exitErr):
			return KillProcess(pid)
		default:
			return fmt.Errorf("Failed to run wsl kill: %w", err)
		}
	}
	_, err := SilentCommand("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).Output()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exitErr):
		return fmt.Errorf("taskkill failed: %s", exitErr.Stderr)
	default:
		return fmt.Errorf("Failed to run taskkill: %w", err)
	}
}
