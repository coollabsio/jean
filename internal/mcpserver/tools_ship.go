package mcpserver

import (
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/secrets"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Worktree diff, ship-loop, run-environment, current-context and secret
// tools.

const (
	defaultMCPDiffMaxBytes = 60_000
	maxMCPDiffBytes        = 200_000
)

func init() {
	registerTools(map[string]toolFunc{
		"get_worktree_changes": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			maxFiles, ok := c.args.u64("maxFiles")
			if !ok {
				maxFiles = 100
			}
			return dispatch(c.ctx, c.rt, "get_worktree_changes", map[string]any{"worktreeId": id, "maxFiles": clamp(maxFiles, 1, 500)})
		},
		"get_worktree_diff": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			var path any
			if p, ok := c.args.str("path"); ok {
				path = p
			}
			maxBytes, ok := c.args.u64("maxBytes")
			if !ok {
				maxBytes = defaultMCPDiffMaxBytes
			}
			return dispatch(c.ctx, c.rt, "get_worktree_diff", map[string]any{
				"worktreeId": id,
				"diffType":   c.args.strOr("diffType", "uncommitted"),
				"path":       path,
				"maxBytes":   clamp(maxBytes, 1, maxMCPDiffBytes),
			})
		},
		"create_commit": func(c *call) (any, error) {
			id, path, err := activeWorktree(c)
			if err != nil {
				return nil, err
			}
			push, _ := c.args.boolean("push")
			payload := map[string]any{"worktreePath": path, "push": push}
			setOptional(payload, "remote", c.args.optionalStr("remote"))
			if n, ok := numberEither(c.args, "prNumber", "pr_number"); ok {
				payload["prNumber"] = uint32(n)
			}
			if files := stringArray(c.args, "specificFiles", "specific_files"); len(files) > 0 {
				payload["specificFiles"] = files
			}
			if err := setAIOptions(c, payload, id, "", func(m preferences.MagicPromptBackends) *string { return m.CommitMessageBackend }); err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "create_commit_with_ai", payload)
		},
		"push_worktree": func(c *call) (any, error) {
			_, path, err := activeWorktree(c)
			if err != nil {
				return nil, err
			}
			payload := map[string]any{"worktreePath": path}
			setOptional(payload, "remote", c.args.optionalStr("remote"))
			if n, ok := numberEither(c.args, "prNumber", "pr_number"); ok {
				payload["prNumber"] = uint32(n)
			}
			return dispatch(c.ctx, c.rt, "git_push", payload)
		},
		"detect_open_pr": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			base, err := isBaseWorktree(c.rt, id)
			if err != nil || base {
				return nil, err
			}
			path, err := resolveWorktreePath(c.rt, id)
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "detect_open_pr_for_branch", map[string]any{"worktreePath": path})
		},
		"link_worktree_pr": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			if err := ensureWorktreeCanLinkPR(c.rt, id); err != nil {
				return nil, err
			}
			prNumber, ok := positiveU32(c.args, "prNumber", "pr_number")
			if !ok {
				return nil, invalidParams("missing or invalid 'prNumber'")
			}
			path, err := resolveWorktreePath(c.rt, id)
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "link_worktree_pr", map[string]any{"worktreeId": id, "worktreePath": path, "prNumber": prNumber})
		},
		"link_session_issue": func(c *call) (any, error) {
			sessionID, err := c.args.requireStr("sessionId")
			if err != nil {
				return nil, err
			}
			issueNumber, ok := positiveU32(c.args, "issueNumber", "issue_number")
			if !ok {
				return nil, invalidParams("missing or invalid 'issueNumber'")
			}
			worktreeID, _, err := resolveSessionWorktree(c.rt, sessionID)
			if err != nil {
				return nil, err
			}
			if err := ensureWorktreeNotArchived(c.rt, worktreeID); err != nil {
				return nil, err
			}
			project, err := resolveWorktreeProject(c.rt, worktreeID)
			if err != nil {
				return nil, err
			}
			result, err := dispatch(c.ctx, c.rt, "load_issue_context", map[string]any{"sessionId": sessionID, "issueNumber": issueNumber, "projectPath": project.Path})
			if err != nil {
				return nil, err
			}
			c.rt.EmitCacheInvalidation("contexts")
			return result, nil
		},
		"unlink_worktree_pr": func(c *call) (any, error) {
			id, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			if err := ensureWorktreeNotArchived(c.rt, id); err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "clear_worktree_pr", map[string]any{"worktreeId": id})
		},
		"create_pull_request": createPullRequest,
		"merge_pull_request": func(c *call) (any, error) {
			_, path, err := activeWorktree(c)
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "merge_github_pr", map[string]any{"worktreePath": path})
		},
		"run_review": func(c *call) (any, error) {
			id, path, err := activeWorktree(c)
			if err != nil {
				return nil, err
			}
			payload := map[string]any{"worktreePath": path}
			named := c.args.optionalStr("backend")
			if err := setAIOptions(c, payload, id, named, func(m preferences.MagicPromptBackends) *string { return m.CodeReviewBackend }); err != nil {
				return nil, err
			}
			setOptional(payload, "backend", named)
			return dispatch(c.ctx, c.rt, "run_review_with_ai", payload)
		},
		"request_coderabbit_review": requestCodeRabbitReview,
		"get_run_environments": func(c *call) (any, error) {
			return dispatch(c.ctx, c.rt, "get_run_environments", map[string]any{
				"worktreeId": optionalEither(c.args, "worktreeId", "worktree_id"),
				"projectId":  optionalEither(c.args, "projectId", "project_id"),
			})
		},
		"start_run_environment": startRunEnvironment,
		"get_current_context": func(c *call) (any, error) {
			if !isSessionID(c.source) {
				return nil, noCurrentContextError(c.source)
			}
			worktreeID, path, err := resolveSessionWorktree(c.rt, c.source)
			if err != nil {
				return nil, noCurrentContextError(c.source)
			}
			project, err := resolveWorktreeProject(c.rt, worktreeID)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"sessionId":    c.source,
				"worktreeId":   worktreeID,
				"worktreePath": path,
				"projectId":    project.ID,
				"projectName":  project.Name,
				"projectPath":  project.Path,
			}, nil
		},
		"request_secret": func(c *call) (any, error) {
			if !isSessionID(c.source) {
				return nil, invalidParams("request_secret works only in a Jean chat session.")
			}
			for _, limit := range []struct {
				key string
				max int
			}{{"label", 80}, {"reason", 500}} {
				v, err := c.args.requireNonEmptyStr(limit.key)
				if err != nil {
					return nil, err
				}
				if len([]rune(v)) > limit.max {
					return nil, invalidParams("%s must be at most %d characters", limit.key, limit.max)
				}
			}
			return map[string]any{
				"status": "shown",
				"note":   "The user sees the secret card. End your turn now. When the user saves, the next user message gives the file path. Read the file only inside a shell command and never print the value.",
			}, nil
		},
		"get_secret": func(c *call) (any, error) {
			if !isSessionID(c.source) {
				return nil, invalidParams("get_secret works only in a Jean chat session.")
			}
			label, err := c.args.requireNonEmptyStr("label")
			if err != nil {
				return nil, err
			}
			// Scoped to the calling session's project: GetSecret only finds
			// secrets that this session's owner saved.
			saved, err := secrets.GetSecret(c.rt, c.source, label)
			if err != nil {
				return nil, invalidParams("%s", err.Error())
			}
			return map[string]any{
				"label":     label,
				"path":      saved.Path,
				"retention": saved.Retention,
				"note":      "Read the file only inside a shell command. Never print the value.",
			}, nil
		},
		"list_secrets": func(c *call) (any, error) {
			if !isSessionID(c.source) {
				return nil, invalidParams("list_secrets works only in a Jean chat session.")
			}
			entries, err := secrets.ListSecrets(c.rt, c.source, false)
			if err != nil {
				return nil, err
			}
			list := make([]any, 0, len(entries))
			for _, s := range entries {
				list = append(list, map[string]any{"label": s.Label, "retention": s.Retention, "savedAt": s.SavedAt})
			}
			return map[string]any{
				"count":   len(list),
				"secrets": list,
				"note":    "The user sees these secrets in a card with Delete buttons. End your turn now.",
			}, nil
		},
	})
}

func clamp(v, lo, hi uint64) uint64 { return max(lo, min(v, hi)) }

// activeWorktree resolves worktreeId to an active worktree's id and path.
func activeWorktree(c *call) (id, path string, err error) {
	if id, err = c.args.requireStr("worktreeId"); err != nil {
		return "", "", err
	}
	if err = ensureWorktreeNotArchived(c.rt, id); err != nil {
		return "", "", err
	}
	path, err = resolveWorktreePath(c.rt, id)
	return id, path, err
}

func setOptional(payload map[string]any, key, value string) {
	if value != "" {
		payload[key] = value
	}
}

// optionalEither is optional_str(a).or_else(|| optional_str(b)); nil when
// both are blank.
func optionalEither(a args, key, alt string) any {
	if v := a.optionalStr(key); v != "" {
		return v
	}
	if v := a.optionalStr(alt); v != "" {
		return v
	}
	return nil
}

// setAIOptions copies the magic-prompt overrides that commit, PR and review
// tools accept. The request runs on the named backend, else on the one the
// settings give the operation. Each backend runs it read-only, except Kimi:
// its CLI approves every tool, so a prompt of the caller needs yolo there.
func setAIOptions(c *call, payload map[string]any, worktreeID, named string, pick func(preferences.MagicPromptBackends) *string) error {
	a := c.args
	if v := optionalEither(a, "customPrompt", "custom_prompt"); v != nil {
		if mode, ok := callerExecutionMode(c.rt, c.source); ok && mode != "yolo" {
			prefs, err := preferences.Load(c.rt)
			if err != nil {
				return internalErr("%s", err.Error())
			}
			projects.ApplyEffectiveMagic(c.rt, &prefs, worktreeID, "")
			if saved := pick(prefs.MagicPromptBackends); named == "" && saved != nil {
				named = *saved
			}
			if backend.ResolveMagicPromptBackend(c.rt, named, &worktreeID) == model.BackendKimi {
				return invalidParams("customPrompt is not possible on Kimi in %s mode: Kimi cannot run it read-only. Omit customPrompt.", mode)
			}
		}
		payload["customPrompt"] = v
	}
	setOptional(payload, "model", a.optionalStr("model"))
	if v := optionalEither(a, "reasoningEffort", "reasoning_effort"); v != nil {
		payload["reasoningEffort"] = v
	}
	return nil
}

// either is args.get(key).or_else(|| args.get(alt)).
func either(a args, key, alt string) any {
	if v, ok := a[key]; ok {
		return v
	}
	return a[alt]
}

func numberEither(a args, key, alt string) (uint64, bool) {
	return jsonU64(either(a, key, alt))
}

// positiveU32 is a number that fits u32 and is above zero.
func positiveU32(a args, key, alt string) (uint32, bool) {
	n, ok := numberEither(a, key, alt)
	if !ok || n == 0 || n > 1<<32-1 {
		return 0, false
	}
	return uint32(n), true
}

// stringArray keeps the strings of an array argument.
func stringArray(a args, key, alt string) []string {
	items, _ := either(a, key, alt).([]any)
	var out []string
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func createPullRequest(c *call) (any, error) {
	id, err := c.args.requireStr("worktreeId")
	if err != nil {
		return nil, err
	}
	if err := ensureWorktreeCanLinkPR(c.rt, id); err != nil {
		return nil, err
	}
	path, err := resolveWorktreePath(c.rt, id)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"worktreePath": path}
	if v := optionalEither(c.args, "sessionId", "session_id"); v != nil {
		payload["sessionId"] = v
	}
	if err := setAIOptions(c, payload, id, "", func(m preferences.MagicPromptBackends) *string { return m.PRContentBackend }); err != nil {
		return nil, err
	}
	result, err := dispatch(c.ctx, c.rt, "create_pr_with_ai_content", payload)
	if err != nil {
		return nil, err
	}
	prNumber, ok := jsonU64(field(result, "pr_number"))
	if !ok || prNumber > 1<<32-1 {
		return nil, internalErr("PR result is missing pr_number")
	}
	prURL, ok := field(result, "pr_url").(string)
	if !ok {
		return nil, internalErr("PR result is missing pr_url")
	}
	if _, err := dispatch(c.ctx, c.rt, "save_worktree_pr", map[string]any{"worktreeId": id, "prNumber": prNumber, "prUrl": prURL}); err != nil {
		return nil, err
	}
	return result, nil
}

// requestCodeRabbitReview posts the CodeRabbit trigger comment on prNumber,
// else on the linked PR. The command also links the PR and labels the
// worktree, so it gets the worktree id only when that keeps the link valid:
// base worktrees have no PR link, and another PR must not replace a link.
func requestCodeRabbitReview(c *call) (any, error) {
	id, path, err := activeWorktree(c)
	if err != nil {
		return nil, err
	}
	worktree, err := resolveWorktree(c.rt, id)
	if err != nil {
		return nil, err
	}
	base, err := isBaseWorktree(c.rt, id)
	if err != nil {
		return nil, err
	}
	linked := worktree.PRNumber
	payload := map[string]any{"worktreePath": path}
	if either(c.args, "prNumber", "pr_number") != nil {
		prNumber, ok := positiveU32(c.args, "prNumber", "pr_number")
		if !ok {
			return nil, invalidParams("missing or invalid 'prNumber'")
		}
		payload["prNumber"] = prNumber
		if !base && (linked == nil || *linked == prNumber) {
			payload["worktreeId"] = id
		}
	} else if linked != nil && !base {
		payload["prNumber"] = *linked
		payload["worktreeId"] = id
	} else {
		return nil, invalidParams("No PR is linked to this worktree. Pass 'prNumber'.")
	}
	return dispatch(c.ctx, c.rt, "trigger_coderabbit_pr_review", payload)
}

// startRunEnvironment reuses a running environment, else starts a run
// command from the worktree's jean.json in a new terminal. Only configured
// commands run, and a session below yolo needs the user's approval, because it
// can edit jean.json (approveRunCommand).
func startRunEnvironment(c *call) (any, error) {
	worktreeID, path, err := activeWorktree(c)
	if err != nil {
		return nil, err
	}
	requested := c.args.optionalStr("command")
	existing, err := dispatch(c.ctx, c.rt, "get_run_environments", map[string]any{"worktreeId": worktreeID})
	if err != nil {
		return nil, err
	}
	envs, _ := field(existing, "environments").([]any)
	for _, env := range envs {
		running, _ := field(env, "running").(bool)
		command, _ := field(env, "command").(string)
		if running && (requested == "" || command == requested) {
			return map[string]any{"started": false, "reused": true, "environment": env}, nil
		}
	}

	scriptsRaw, err := dispatch(c.ctx, c.rt, "get_run_scripts", map[string]any{"worktreePath": path})
	if err != nil {
		return nil, err
	}
	scripts, ok := scriptsRaw.([]any)
	if !ok {
		return nil, internalErr("Invalid run-script response")
	}
	command := ""
	switch {
	case requested != "":
		for _, s := range scripts {
			if s == requested {
				command = requested
				break
			}
		}
		if command == "" {
			return nil, invalidParams("Run command is not configured in jean.json: %s", requested)
		}
	default:
		first, ok := firstOf(scripts).(string)
		if !ok {
			return nil, invalidParams("No run command configured in jean.json for this worktree")
		}
		command = first
	}
	if err := approveRunCommand(c, worktreeID, path, command); err != nil {
		return nil, err
	}

	terminalID := "run-" + core.NewUUID()
	if _, err := dispatch(c.ctx, c.rt, "start_terminal", map[string]any{
		"terminalId":   terminalID,
		"worktreePath": path,
		"cols":         80,
		"rows":         24,
		"command":      command,
		"commandArgs":  nil,
		"sessionId":    nil,
	}); err != nil {
		return nil, err
	}
	after, err := dispatch(c.ctx, c.rt, "get_run_environments", map[string]any{"worktreeId": worktreeID})
	if err != nil {
		return nil, err
	}
	var started any
	envs, _ = field(after, "environments").([]any)
	for _, env := range envs {
		if field(env, "terminalId") == terminalID {
			started = env
			break
		}
	}
	if started == nil {
		return nil, internalErr("Started Run environment was not found")
	}
	// Panel layout is per client: connected UIs record the terminal from
	// this event.
	if err := c.rt.Emit("run-environment:started", map[string]any{"worktreeId": worktreeID, "terminalId": terminalID, "command": command}); err != nil {
		return nil, err
	}
	return map[string]any{"started": true, "reused": false, "environment": started}, nil
}

func firstOf(items []any) any {
	if len(items) == 0 {
		return nil
	}
	return items[0]
}

// noCurrentContextError explains that get_current_context needs a Jean
// chat session as the caller.
func noCurrentContextError(source string) error {
	return internalErr("No Jean session context present for source '%s'. get_current_context only works for MCP calls made from Jean-spawned chat sessions, where JEAN_MCP_SESSION is a real Jean session id. For manual/global MCP clients, use explicit-id tools instead: list_projects -> list_worktrees(projectId) -> list_sessions(worktreeId), then get_session_status(sessionId), get_worktree_changes(worktreeId), or get_worktree_diff(worktreeId).", source)
}
