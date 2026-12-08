//go:build unix

package serverupdate

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/coollabsio/jean/internal/platform"
)

// restartServerProcess restarts through systemd when the server runs as a
// loaded unit, and re-execs the (now replaced) binary otherwise.
func restartServerProcess() error {
	if trySystemdRestart() {
		// systemd stops this process shortly.
		os.Exit(0)
	}
	exe, err := executablePath()
	if err != nil {
		return err
	}
	argv := append([]string{exe}, os.Args[1:]...)
	if err := syscall.Exec(exe, argv, os.Environ()); err != nil {
		return fmt.Errorf("Failed to re-exec jean-server: %v", err)
	}
	return nil
}

func trySystemdRestart() bool {
	service := os.Getenv("JEAN_SERVER_SERVICE")
	if strings.TrimSpace(service) == "" {
		service = "jean-server.service"
	}
	out, err := platform.SilentCommand("systemctl", "show", "--property=LoadState", "--value", service).Output()
	if err != nil || strings.TrimSpace(string(out)) != "loaded" {
		return false
	}
	return platform.SilentCommand("systemctl", "restart", "--no-block", service).Run() == nil
}
