package mcpserver

import (
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// These resolve the ids an MCP client passes. Every tool that takes a
// projectId, worktreeId or sessionId goes through one of them, so a client
// can only reach records Jean knows about. Rust: resolve_* in
// jean_mcp_core.rs.

func loadProjects(rt *core.Runtime) (*projects.ProjectsData, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, internalErr("load_projects_data: %s", err.Error())
	}
	return data, nil
}

func resolveProject(rt *core.Runtime, projectID string) (*projects.Project, error) {
	data, err := loadProjects(rt)
	if err != nil {
		return nil, err
	}
	p := data.FindProject(projectID)
	if p == nil {
		return nil, invalidParams("Unknown projectId: %s", projectID)
	}
	return p, nil
}

// resolveProjectPath: Rust resolve_project_path.
func resolveProjectPath(rt *core.Runtime, projectID string) (string, error) {
	p, err := resolveProject(rt, projectID)
	if err != nil {
		return "", err
	}
	return p.Path, nil
}

func resolveWorktree(rt *core.Runtime, worktreeID string) (*projects.Worktree, error) {
	data, err := loadProjects(rt)
	if err != nil {
		return nil, err
	}
	w := data.FindWorktree(worktreeID)
	if w == nil {
		return nil, invalidParams("Unknown worktreeId: %s", worktreeID)
	}
	return w, nil
}

// resolveWorktreePath: Rust resolve_worktree_path.
func resolveWorktreePath(rt *core.Runtime, worktreeID string) (string, error) {
	w, err := resolveWorktree(rt, worktreeID)
	if err != nil {
		return "", err
	}
	return w.Path, nil
}

// resolveWorktreeProject returns the worktree's project. Rust:
// resolve_worktree_project (the project's id, name and path).
func resolveWorktreeProject(rt *core.Runtime, worktreeID string) (*projects.Project, error) {
	data, err := loadProjects(rt)
	if err != nil {
		return nil, err
	}
	w := data.FindWorktree(worktreeID)
	if w == nil {
		return nil, invalidParams("Unknown worktreeId: %s", worktreeID)
	}
	p := data.FindProject(w.ProjectID)
	if p == nil {
		return nil, internalErr("Worktree %s has no parent project", worktreeID)
	}
	return p, nil
}

// resolveSessionWorktree returns the worktree id and path of a session.
// Rust: resolve_session_worktree.
func resolveSessionWorktree(rt *core.Runtime, sessionID string) (worktreeID, worktreePath string, err error) {
	metadata, lerr := store.LoadMCPSessionMetadata(rt, sessionID)
	if lerr != nil {
		return "", "", internalErr("load_metadata: %s", lerr.Error())
	}
	if metadata == nil {
		return "", "", invalidParams("Unknown sessionId: %s", sessionID)
	}
	path, err := resolveWorktreePath(rt, metadata.WorktreeID)
	if err != nil {
		return "", "", err
	}
	return metadata.WorktreeID, path, nil
}

// worktreeArchivedAt is the worktree's archived_at, nil when it is active
// or unknown. Rust: chat::worktree_archived_at.
func worktreeArchivedAt(rt *core.Runtime, worktreeID string) *uint64 {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil
	}
	if w := data.FindWorktree(worktreeID); w != nil {
		return w.ArchivedAt
	}
	return nil
}

// ensureWorktreeNotArchived rejects MCP mutations and runs on a worktree
// that is no longer active. Rust: ensure_mcp_worktree_not_archived.
func ensureWorktreeNotArchived(rt *core.Runtime, worktreeID string) error {
	if worktreeArchivedAt(rt, worktreeID) != nil {
		return invalidParams("Worktree is no longer active (worktreeId: %s).", worktreeID)
	}
	return nil
}

// isBaseWorktree: Rust is_mcp_base_worktree.
func isBaseWorktree(rt *core.Runtime, worktreeID string) (bool, error) {
	w, err := resolveWorktree(rt, worktreeID)
	if err != nil {
		return false, err
	}
	return w.SessionType == projects.SessionBase, nil
}

// ensureWorktreeCanLinkPR: Rust ensure_mcp_worktree_can_link_pr.
func ensureWorktreeCanLinkPR(rt *core.Runtime, worktreeID string) error {
	if err := ensureWorktreeNotArchived(rt, worktreeID); err != nil {
		return err
	}
	base, err := isBaseWorktree(rt, worktreeID)
	if err != nil {
		return err
	}
	if base {
		return invalidParams("Base worktrees cannot be linked to pull requests")
	}
	return nil
}

// chatDelegationOrigin is the chat session behind an MCP call, nil when
// there is none: manual MCP clients ("manual-dev", "manual-prod") have no
// session, and a session sending to itself owes itself nothing. Rust:
// chat_delegation_origin.
func chatDelegationOrigin(rt *core.Runtime, source, targetSessionID string) *model.SessionMetadata {
	if source == targetSessionID {
		return nil
	}
	metadata, err := store.LoadMetadata(rt, source)
	if err != nil {
		return nil
	}
	return metadata
}

// ensureSessionCanRun rejects MCP send_chat_message when the session was
// deleted or its worktree is inactive. A new session has no metadata until
// its first run and can not be deleted yet. Rust: ensure_mcp_session_can_run
// with chat::ensure_session_can_run.
func ensureSessionCanRun(rt *core.Runtime, sessionID, worktreeID string) error {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return internalErr("load_metadata: %s", err.Error())
	}
	if metadata != nil && metadata.ArchivedAt != nil {
		return invalidParams("Session was deleted and cannot run (sessionId: %s).", sessionID)
	}
	if worktreeArchivedAt(rt, worktreeID) != nil {
		return invalidParams("Worktree is no longer active and cannot run sessions (worktreeId: %s).", worktreeID)
	}
	return nil
}
