//go:build unix

package server

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// startFakeToolCommand mimics a tool command Codex left running: Codex starts
// them with setsid().
func startFakeToolCommand() {
	pidFile := os.Getenv("JEAN_FAKE_CODEX_TOOL_PID_FILE")
	if pidFile == "" {
		return
	}
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if os.Getenv("JEAN_FAKE_CODEX_TOOL_INHERIT_STDERR") == "1" {
		cmd.Stderr = os.Stderr
	}
	if cmd.Start() == nil {
		_ = os.WriteFile(pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
		go cmd.Wait()
	}
}
