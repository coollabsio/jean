//go:build windows

package opencodeserver

import (
	"os/exec"
	"syscall"
)

const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

// startOwnProcessGroup lets stop kill the server's whole process tree.
// SilentCommand sets CREATE_NO_WINDOW, but CreationFlags replaces it.
func startOwnProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	}
	cmd.SysProcAttr.CreationFlags = createNewProcessGroup | createNoWindow
}
