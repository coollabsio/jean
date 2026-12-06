package sessions

import (
	"context"

	"github.com/coollabsio/jean/internal/chat/mcp"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	mcp.SetServerLister(func(ctx context.Context, rt *core.Runtime, backend, worktreePath string) ([]mcp.ServerInfo, error) {
		return GetMCPServers(ctx, rt, backend, worktreePath), nil
	})
	// Plugin servers and ChatGPT apps that only the Codex app-server knows
	// (Rust mcp_external::fetch "codex").
	mcp.RegisterRefresher("codex", func(rt *core.Runtime, worktreePath string) ([]mcp.ExternalServer, error) {
		return codex.ListAppServerServers(context.Background(), rt, worktreePath)
	})
	// A new server project starts with one session in the server default
	// mode, not an implicit "Session 1" (Rust servers.rs: save_empty_index,
	// then create_session).
	projects.InitServerSession = func(ctx context.Context, rt *core.Runtime, worktreeID, worktreePath string) error {
		if err := store.SaveEmptyIndex(rt, worktreeID); err != nil {
			return err
		}
		_, err := CreateSession(ctx, rt, CreateSessionArgs{WorktreeID: worktreeID, WorktreePath: worktreePath})
		return err
	}
}
