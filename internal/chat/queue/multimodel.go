package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// "Prompt multiple models": start_prompt_on_models creates one worktree per
// target and runs sendPromptToNewWorktree for each in the background. The
// session commands belong to internal/chat/sessions, a sibling slice, so
// this calls them through the command registry.

var (
	worktreeReadyTimeout = 180 * time.Second
	worktreePollInterval = 500 * time.Millisecond
)

// waitForWorktreePath polls until the new worktree is in the projects file.
func waitForWorktreePath(ctx context.Context, rt *core.Runtime, worktreeID string) (string, error) {
	started := time.Now()
	for {
		data, err := projects.LoadProjectsData(rt)
		if err == nil {
			if w := data.FindWorktree(worktreeID); w != nil {
				return w.Path, nil
			}
			err = fmt.Errorf("Worktree not found: %s", worktreeID)
		}
		if time.Since(started) >= worktreeReadyTimeout {
			return "", fmt.Errorf("worktree not ready after %ds: %v", int(worktreeReadyTimeout.Seconds()), err)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(worktreePollInterval):
		}
	}
}

// dispatch runs a registered command with args.
func dispatch(ctx context.Context, rt *core.Runtime, name string, args map[string]any, result any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	out, err := core.Dispatch(ctx, rt, name, raw)
	if err != nil || result == nil {
		return err
	}
	return json.Unmarshal(out, result)
}

func sendPromptToNewWorktree(ctx context.Context, rt *core.Runtime, worktreeID, prompt string, attachments projects.PromptAttachments, target projects.PromptModelTarget, executionMode, thinkingLevel string) error {
	path, err := waitForWorktreePath(ctx, rt, worktreeID)
	if err != nil {
		return err
	}
	base := map[string]any{"worktreeId": worktreeID, "worktreePath": path}
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}

	var sessions struct {
		ActiveSessionID *string `json:"active_session_id"`
		Sessions        []struct {
			ID string `json:"id"`
		} `json:"sessions"`
	}
	if err := dispatch(ctx, rt, "get_sessions", with(map[string]any{"includeMessageCounts": false}), &sessions); err != nil {
		return err
	}
	var sessionID string
	switch {
	case sessions.ActiveSessionID != nil:
		sessionID = *sessions.ActiveSessionID
	case len(sessions.Sessions) > 0:
		sessionID = sessions.Sessions[0].ID
	default:
		var created struct {
			ID string `json:"id"`
		}
		if err := dispatch(ctx, rt, "create_session", with(map[string]any{"backend": target.Backend}), &created); err != nil {
			return err
		}
		sessionID = created.ID
	}
	base["sessionId"] = sessionID

	steps := []struct {
		name string
		args map[string]any
	}{
		{"set_session_backend", map[string]any{"backend": target.Backend}},
		{"set_session_model", map[string]any{"model": target.Model}},
		{"set_session_provider", map[string]any{"provider": target.Provider}},
	}
	if target.EffortLevel != nil {
		var effort model.EffortLevel
		if err := json.Unmarshal([]byte(fmt.Sprintf("%q", *target.EffortLevel)), &effort); err != nil {
			return fmt.Errorf("invalid effort level %s: %v", *target.EffortLevel, err)
		}
		steps = append(steps, struct {
			name string
			args map[string]any
		}{"set_session_effort_level", map[string]any{"effortLevel": effort}})
	}
	if target.ThinkingLevel != nil {
		thinkingLevel = *target.ThinkingLevel
		steps = append(steps, struct {
			name string
			args map[string]any
		}{"set_session_thinking_level", map[string]any{"thinkingLevel": thinkingLevel}})
	}
	for _, step := range steps {
		if err := dispatch(ctx, rt, step.name, with(step.args), nil); err != nil {
			return err
		}
	}
	if executionMode == "supervised" {
		executionMode = store.ImplementExecutionPolicy(executionMode, model.ParseBackend(target.Backend))
	}
	// Backend-created sessions must persist their mode (legacy default is plan).
	if err := setSessionExecutionMode(rt, worktreeID, sessionID, executionMode); err != nil {
		return err
	}

	// The queue drain fills custom profile, language, chrome and the parallel
	// prompt from preferences.
	queued, err := model.NewValue(map[string]any{
		"id":               core.NewUUID(),
		"message":          prompt,
		"pendingImages":    nonNil(attachments.Images),
		"pendingFiles":     nonNil(attachments.Files),
		"pendingSkills":    []any{},
		"pendingTextFiles": nonNil(attachments.TextFiles),
		"model":            target.Model,
		"provider":         target.Provider,
		"backend":          target.Backend,
		"executionMode":    executionMode,
		"thinkingLevel":    thinkingLevel,
		"effortLevel":      target.EffortLevel,
		"allowAllTools":    true,
		"defaultMcpConfig": true,
		"queuedAt":         uint64(time.Now().UnixMilli()),
	})
	if err != nil {
		return err
	}
	if _, err := push(rt, worktreeID, path, sessionID, queued); err != nil {
		return err
	}
	rt.EmitCacheInvalidation("sessions")
	return nil
}

// setSessionExecutionMode stores the session's execution mode. It is not a
// command.
func setSessionExecutionMode(rt *core.Runtime, worktreeID, sessionID, mode string) error {
	switch mode {
	case "plan", "build", "yolo", "supervised", "auto":
	default:
		return fmt.Errorf("Unsupported execution mode: %s", mode)
	}
	return store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(sessionID)
		if session == nil {
			return fmt.Errorf("Session not found: %s", sessionID)
		}
		if err := store.ValidateExecutionPolicy(mode, session.Backend); err != nil {
			return err
		}
		session.SetExecutionPolicy(&mode)
		return nil
	})
}
