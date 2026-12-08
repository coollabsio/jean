//go:build unix

package platform

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func hideWindow(*exec.Cmd) {}

func startProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func killProcessGroup(pid int) { _ = unix.Kill(-pid, unix.SIGKILL) }

// IsProcessAlive reports whether pid exists (kill(pid, 0)). EPERM means it
// exists but belongs to another user. A pid <= 0 is never a spawned child:
// kill(0, 0) targets the caller's process group and would report "alive"
// forever, so it counts as dead.
func IsProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := unix.Kill(pid, 0)
	return err == nil || err == unix.EPERM
}

// signalProcess refuses pid <= 0, which kill(2) would apply to a whole
// process group (pid 0 is Jean's own group).
func signalProcess(pid int, sig unix.Signal, verb string) error {
	if pid <= 0 {
		return fmt.Errorf("Failed to %s process %d: invalid pid", verb, pid)
	}
	if err := unix.Kill(pid, sig); err != nil {
		return fmt.Errorf("Failed to %s process %d: %w", verb, pid, err)
	}
	return nil
}

// KillProcess sends SIGKILL to pid.
func KillProcess(pid int) error { return signalProcess(pid, unix.SIGKILL, "kill") }

// TerminateProcess sends SIGTERM to pid.
func TerminateProcess(pid int) error { return signalProcess(pid, unix.SIGTERM, "terminate") }

// collectDescendantPIDs returns every process with root as an ancestor, by
// walking the PPID table from ps.
//
// A process-group kill is not enough for terminal shells: foreground jobs run
// in a different process group (job control), and bun/node often reparent
// workers. Closing a Jean terminal must still reap them, or they keep holding
// ports (issue #635).
func collectDescendantPIDs(root int) []int {
	out, err := SilentCommand("ps", "-eo", "pid=,ppid=").Output()
	if err != nil {
		return nil
	}
	children := map[int][]int{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(fields[0])
		ppid, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		children[ppid] = append(children[ppid], pid)
	}

	var descendants []int
	visited := map[int]bool{root: true}
	stack := []int{root}
	for len(stack) > 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, kid := range children[current] {
			if !visited[kid] {
				visited[kid] = true
				descendants = append(descendants, kid)
				stack = append(stack, kid)
			}
		}
	}
	return descendants
}

// HasDescendantInOtherSession reports whether any live descendant of root
// runs in a different session than root (some descendant called setsid()).
func HasDescendantInOtherSession(root int) bool {
	rootSID, err := unix.Getsid(root)
	if err != nil {
		return false
	}
	for _, pid := range collectDescendantPIDs(root) {
		if sid, err := unix.Getsid(pid); err == nil && sid != rootSID {
			return true
		}
	}
	return false
}

// KillProcessTree kills pid and all its descendants: a process-group
// SIGKILL, then SIGKILL to each descendant found by a PPID walk (job-control
// children often live in another process group), then pid itself.
func KillProcessTree(pid int) error {
	if pid <= 0 {
		return fmt.Errorf("Failed to kill process %d: invalid pid", pid)
	}
	// Snapshot the tree before any kill: once the shell dies, its job-control
	// children reparent to init and become unreachable from pid.
	descendants := collectDescendantPIDs(pid)
	_ = unix.Kill(-pid, unix.SIGKILL)
	for _, child := range descendants {
		_ = unix.Kill(child, unix.SIGKILL)
	}
	// ESRCH after the group kill means pid is already gone: success.
	if err := KillProcess(pid); err != nil && IsProcessAlive(pid) {
		return err
	}
	return nil
}
