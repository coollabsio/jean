package chatops

import (
	"fmt"
	"sync"
)

// Shared plumbing for the chatops commands. The command bodies live in one
// file per Rust command group; the git.rs ports they share are in git.go and
// the worktree context files in contexts.go.

// recordsMu serializes every chatops load-modify-save of projects.json.
// projects' own lock covers a single load or save only (as PROJECTS_LOCK in
// Rust), so concurrent creations (start_prompt_on_models) and background
// deletes would otherwise drop each other's worktree records.
var recordsMu sync.Mutex

func errWorktreeNotFound(id string) error { return fmt.Errorf("Worktree not found: %s", id) }
func errProjectNotFound(id string) error  { return fmt.Errorf("Project not found: %s", id) }

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
