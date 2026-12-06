package background

import (
	"sync/atomic"

	"github.com/coollabsio/jean/internal/core"
)

// Steps of the loop that higher packages own. They install them
// from init(); until then the loop skips the step.
var hooks struct {
	wakeupFirer     atomic.Pointer[func(*core.Runtime)]
	mergedPRCleanup atomic.Pointer[func(rt *core.Runtime, worktreeID string, prNumber uint32) error]
}

// SetWakeupFirer installs the scheduled-wakeup firer, run every 10 seconds.
func SetWakeupFirer(fn func(rt *core.Runtime)) { hooks.wakeupFirer.Store(&fn) }

// SetMergedPRCleanup installs the merged-PR worktree cleanup, run
// after a pr:status-update whose display_status is "merged". The hook checks
// the user's auto-cleanup preference itself.
func SetMergedPRCleanup(fn func(rt *core.Runtime, worktreeID string, prNumber uint32) error) {
	hooks.mergedPRCleanup.Store(&fn)
}
