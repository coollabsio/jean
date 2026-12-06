package background

import (
	"sync/atomic"

	"github.com/coollabsio/jean/internal/core"
)

// Chat-owned steps the Rust loop calls directly. Higher packages install them
// from init(); until then the loop skips the step.
var hooks struct {
	wakeupFirer     atomic.Pointer[func(*core.Runtime)]
	mergedPRCleanup atomic.Pointer[func(rt *core.Runtime, worktreeID string, prNumber uint32) error]
}

// SetWakeupFirer installs chat::wakeup::fire_due, run every 10 seconds.
func SetWakeupFirer(fn func(rt *core.Runtime)) { hooks.wakeupFirer.Store(&fn) }

// SetMergedPRCleanup installs projects::cleanup_worktree_for_merged_pr, run
// after a pr:status-update whose display_status is "merged". The hook checks
// the user's auto-cleanup preference itself.
func SetMergedPRCleanup(fn func(rt *core.Runtime, worktreeID string, prNumber uint32) error) {
	hooks.mergedPRCleanup.Store(&fn)
}
