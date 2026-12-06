//go:build !unix

package serverupdate

import (
	"fmt"
	"os"

	"github.com/coollabsio/jean/internal/platform"
)

// restartServerProcess spawns the replaced binary and exits. Unreachable in
// practice: updateEligibility only allows Linux.
func restartServerProcess() error {
	exe, err := executablePath()
	if err != nil {
		return err
	}
	if err := platform.SilentCommand(exe, os.Args[1:]...).Start(); err != nil {
		return fmt.Errorf("Failed to spawn updated jean-server: %v", err)
	}
	os.Exit(0)
	return nil
}
