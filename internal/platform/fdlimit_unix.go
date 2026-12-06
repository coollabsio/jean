//go:build darwin || linux

package platform

import (
	"log"
	"syscall"
)

// RaiseFDLimit raises the open-file soft limit (RLIMIT_NOFILE) to the hard
// limit.
//
// macOS GUI apps start with a low soft limit (often 256). Jean spawns many
// short-lived children (git, claude, gh), each needing pipe fds; with 100+
// worktrees a bulk git-status refresh can hit EMFILE and break coinciding CLI
// spawns.
//
// Go's runtime already raises its own soft limit at startup, but restores the
// original limit in every child it starts unless the program calls
// syscall.Setrlimit. So this always calls Setrlimit, even when the limit is
// already high enough, so that children inherit the raised limit as they did
// under Rust.
func RaiseFDLimit() {
	var rlim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rlim); err != nil {
		log.Printf("raise_fd_limit: getrlimit failed: %v", err)
		return
	}
	oldCur := rlim.Cur
	target := nofileTarget(rlim.Max)
	if oldCur >= target {
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rlim)
		return
	}
	rlim.Cur = target
	err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rlim)
	if err == nil {
		return
	}
	if fallback, ok := nofileFallback(target, oldCur); ok {
		rlim.Cur = fallback
		if syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rlim) == nil {
			return
		}
	}
	log.Printf("raise_fd_limit: setrlimit to %d failed: %v", target, err)
}
