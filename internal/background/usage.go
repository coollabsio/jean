package background

import (
	"context"
	"log"

	"github.com/coollabsio/jean/internal/cli/claude"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/cli/grok"
	"github.com/coollabsio/jean/internal/core"
)

// refreshUsageCaches refreshes the Claude, Codex and Grok usage caches for
// each CLI that is installed and signed in (Rust refresh_usage_caches).
func refreshUsageCaches(ctx context.Context, rt *core.Runtime) {
	if err := refreshClaudeUsage(ctx, rt); err != nil {
		log.Printf("Background usage refresh (Claude) skipped/failed: %v", err)
	}
	if err := refreshCodexUsage(ctx, rt); err != nil {
		log.Printf("Background usage refresh (Codex) skipped/failed: %v", err)
	}
	if err := refreshGrokUsage(ctx, rt); err != nil {
		log.Printf("Background usage refresh (Grok) skipped/failed: %v", err)
	}
}

func refreshClaudeUsage(ctx context.Context, rt *core.Runtime) error {
	if status, err := claude.CheckInstalled(ctx, rt); err != nil || !status.Installed {
		return err
	}
	if auth, err := claude.CheckAuth(ctx, rt); err != nil || !auth.Authenticated {
		return err
	}
	_, err := claude.UsageWithSource(ctx, "background")
	return err
}

func refreshCodexUsage(ctx context.Context, rt *core.Runtime) error {
	if status, err := codex.CheckInstalled(ctx, rt); err != nil || !status.Installed {
		return err
	}
	if auth, err := codex.CheckAuth(ctx, rt); err != nil || !auth.Authenticated {
		return err
	}
	_, err := codex.GetUsage(ctx, rt)
	return err
}

func refreshGrokUsage(ctx context.Context, rt *core.Runtime) error {
	if !grok.CheckInstalled(rt).Installed || !grok.CheckAuth(rt).Authenticated {
		return nil
	}
	_, err := grok.GetUsage(ctx, rt)
	return err
}
