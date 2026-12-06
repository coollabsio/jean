//go:build unix

package opencodeserver

import (
	"os/exec"
	"syscall"
)

// startOwnProcessGroup lets stop kill the server's whole process tree.
func startOwnProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}
