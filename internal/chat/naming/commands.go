package naming

import (
	"context"
	"errors"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
	"github.com/coollabsio/jean/internal/terminal"
)

func init() {
	core.CommandRequired("regenerate_session_name", []string{"worktree_id", "worktree_path", "session_id"}, regenerateSessionNameCmd)
	// source_session_id (alias session_id) and project_name are checked in
	// the handler, in Rust's order.
	core.CommandRequired("generate_context_from_session", []string{"worktree_path", "worktree_id"}, generateContextCmd)
	terminal.SetSessionNamer(TriggerTerminalSessionNaming)
}

type regenerateArgs struct {
	WorktreeID        string  `json:"worktreeId"`
	WorktreePath      string  `json:"worktreePath"`
	SessionID         string  `json:"sessionId"`
	CustomPrompt      *string `json:"customPrompt"`
	Model             *string `json:"model"`
	CustomProfileName *string `json:"customProfileName"`
	ReasoningEffort   *string `json:"reasoningEffort"`
}

// regenerateSessionNameCmd names the session again from its first user
// message, in the background. Rust: regenerate_session_name and its
// dispatch arm (which invalidates "sessions").
func regenerateSessionNameCmd(_ context.Context, rt *core.Runtime, a regenerateArgs) (any, error) {
	messages, err := store.LoadSessionMessages(rt, a.SessionID)
	if err != nil {
		return nil, err
	}
	firstMessage, ok := "", false
	for _, m := range messages {
		if m.Role == model.RoleUser {
			firstMessage, ok = m.Content, true
			break
		}
	}
	if !ok {
		return nil, errors.New("No user messages in session to generate name from")
	}
	namingModel := "sonnet"
	if a.Model != nil {
		namingModel = *a.Model
	}
	var backendOverride *string
	if prefs, err := preferences.Read(rt); err == nil {
		backendOverride = prefs.MagicPromptBackends.SessionNamingBackend
	}
	SpawnNaming(rt, backend.NamingRequest{
		SessionID:           a.SessionID,
		WorktreeID:          a.WorktreeID,
		WorktreePath:        a.WorktreePath,
		FirstMessage:        firstMessage,
		Model:               namingModel,
		GenerateSessionName: true,
		CustomSessionPrompt: a.CustomPrompt,
		CustomProfileName:   a.CustomProfileName,
		BackendOverride:     backendOverride,
		ReasoningEffort:     a.ReasoningEffort,
	})
	rt.EmitCacheInvalidation("sessions")
	return nil, nil
}

// TriggerTerminalSessionNaming auto-names a native terminal session from
// its first prompt: the session name once, and the worktree branch once per
// worktree, each when its preference allows it. Terminal sessions have no
// Jean run messages, so the terminal reports the prompt. Rust:
// trigger_terminal_session_naming.
func TriggerTerminalSessionNaming(rt *core.Runtime, sessionID, firstPrompt string) {
	if strings.TrimSpace(firstPrompt) == "" {
		return
	}
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return
	}
	worktreeID := metadata.WorktreeID
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return
	}
	worktree := data.FindWorktree(worktreeID)
	if worktree == nil {
		return
	}
	sessions, err := store.LoadSessions(rt, worktreeID)
	if err != nil {
		return
	}
	branchCandidate := !sessions.BranchNamingCompleted
	session := sessions.FindSession(sessionID)
	sessionCandidate := session != nil && !session.SessionNamingCompleted
	if !branchCandidate && !sessionCandidate {
		return
	}

	prefs, err := preferences.Load(rt)
	if err != nil {
		return
	}
	generateBranch := branchCandidate && prefs.AutoBranchNaming && shouldAutoNameBranch(worktree)
	generateSession := sessionCandidate && prefs.AutoSessionNaming
	if generateBranch || generateSession {
		var existing []string
		if generateBranch {
			for _, wt := range data.Worktrees {
				existing = append(existing, wt.Name)
			}
		}
		var customPrompt *string
		if generateSession {
			customPrompt = prefs.MagicPrompts.SessionNaming
		}
		SpawnNaming(rt, backend.NamingRequest{
			SessionID:           sessionID,
			WorktreeID:          worktreeID,
			WorktreePath:        worktree.Path,
			FirstMessage:        firstPrompt,
			Model:               prefs.MagicPromptModels.SessionNamingModel,
			ExistingBranchNames: existing,
			GenerateSessionName: generateSession,
			GenerateBranchName:  generateBranch,
			CustomSessionPrompt: customPrompt,
			CustomProfileName:   prefs.MagicPromptProviders.SessionNamingProvider,
			BackendOverride:     prefs.MagicPromptBackends.SessionNamingBackend,
			ReasoningEffort:     prefs.MagicPromptEfforts.SessionNamingEffort,
		})
	}

	_ = store.WithSessionsMut(rt, worktreeID, func(s *model.WorktreeSessions) error {
		if branchCandidate {
			s.BranchNamingCompleted = true
		}
		if sessionCandidate {
			if session := s.FindSession(sessionID); session != nil {
				session.SessionNamingCompleted = true
			}
		}
		return nil
	})
}

// shouldAutoNameBranch: only worktrees still on Jean's random placeholder
// name get a generated branch. Base sessions, PR checkouts and
// existing-branch worktrees (their branch is their own base) keep theirs.
// Rust: commands::should_auto_name_branch.
func shouldAutoNameBranch(wt *projects.Worktree) bool {
	return wt.SessionType != projects.SessionBase &&
		wt.PRNumber == nil &&
		(wt.BaseBranch == nil || *wt.BaseBranch != wt.Branch) &&
		projects.IsGeneratedWorkspaceName(wt.Name)
}
