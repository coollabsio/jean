package mcpserver

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Session tools. Every tool that takes a sessionId resolves it to its
// worktree first, so a client can only reach sessions Jean tracks.

var (
	thinkingLevels = []string{"off", "adaptive", "think", "megathink", "ultrathink"}
	effortLevels   = []string{"off", "adaptive", "minimal", "low", "medium", "high", "xhigh", "max", "persistent", "ultracode"}
)

func init() {
	registerTools(map[string]toolFunc{
		"list_sessions": func(c *call) (any, error) {
			worktreeID, err := c.args.requireStr("worktreeId")
			if err != nil {
				return nil, err
			}
			path, err := resolveWorktreePath(c.rt, worktreeID)
			if err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "list_sessions_summary", map[string]any{"worktreeId": worktreeID, "worktreePath": path})
		},
		"create_session":    createSession,
		"send_chat_message": sendChatMessage,
		"delete_session": func(c *call) (any, error) {
			sessionID, err := c.args.requireStr("sessionId")
			if err != nil {
				return nil, err
			}
			worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
			if err != nil {
				return nil, err
			}
			if _, err := dispatch(c.ctx, c.rt, "close_session", map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path}); err != nil {
				return nil, err
			}
			return map[string]any{"sessionId": sessionID, "action": "delete", "ok": true}, nil
		},
		"reopen_session": func(c *call) (any, error) {
			sessionID, err := c.args.requireStr("sessionId")
			if err != nil {
				return nil, err
			}
			worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
			if err != nil {
				return nil, err
			}
			if err := ensureWorktreeNotArchived(c.rt, worktreeID); err != nil {
				return nil, err
			}
			if _, err := dispatch(c.ctx, c.rt, "restore_session", map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path}); err != nil {
				return nil, err
			}
			return map[string]any{"sessionId": sessionID, "action": "reopen", "ok": true}, nil
		},
		"move_session": moveSession,
		"get_session_status": func(c *call) (any, error) {
			sessionID, err := c.args.requireStr("sessionId")
			if err != nil {
				return nil, err
			}
			if _, _, err := resolveSessionWorktree(c.rt, sessionID); err != nil {
				return nil, err
			}
			return dispatch(c.ctx, c.rt, "get_session_status", map[string]any{"sessionId": sessionID})
		},
		"cancel_session_run": func(c *call) (any, error) {
			sessionID, err := c.args.requireStr("sessionId")
			if err != nil {
				return nil, err
			}
			worktreeID, _, err := resolveSessionWorktree(c.rt, sessionID)
			if err != nil {
				return nil, err
			}
			cancelled, err := dispatch(c.ctx, c.rt, "cancel_chat_message", map[string]any{"sessionId": sessionID, "worktreeId": worktreeID})
			if err != nil {
				return nil, err
			}
			return map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "cancelled": cancelled}, nil
		},
		"search_session_messages": func(c *call) (any, error) {
			query, err := c.args.requireStr("query")
			if err != nil {
				return nil, err
			}
			if len([]rune(strings.TrimSpace(query))) < 3 {
				return nil, invalidParams("Use at least 3 characters")
			}
			limit, ok := c.args.u64("limit")
			if !ok {
				limit = 30
			}
			return dispatch(c.ctx, c.rt, "search_session_messages", map[string]any{"query": query, "limit": min(max(limit, 1), 100)})
		},
		"read_session_messages": func(c *call) (any, error) {
			sessionID, err := c.args.requireStr("sessionId")
			if err != nil {
				return nil, err
			}
			limit, ok := c.args.u64("limit")
			if !ok {
				limit = 50
			}
			limit = min(max(limit, 1), 200)
			worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
			if err != nil {
				return nil, err
			}
			if _, present := c.args["beforeRunIndex"]; present {
				before, ok := c.args.u64("beforeRunIndex")
				if !ok || before > 1<<32-1 {
					return nil, invalidParams("Invalid beforeRunIndex")
				}
				return dispatch(c.ctx, c.rt, "load_older_session_messages", map[string]any{"sessionId": sessionID, "beforeRunIndex": before, "limit": limit})
			}
			return dispatch(c.ctx, c.rt, "get_session", map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path, "limit": limit})
		},
		"set_session_model":    setSessionModel,
		"set_session_settings": setSessionSettings,
		"get_session_capabilities": func(c *call) (any, error) {
			raw, err := c.args.requireStr("backend")
			if err != nil {
				return nil, err
			}
			b, err := normalizeBackendName(raw)
			if err != nil {
				return nil, err
			}
			fast := b == "claude" || b == "codex"
			var convention any
			if fast {
				convention = "append -fast to a supported model id"
			}
			return map[string]any{
				"backend":             b,
				"executionModes":      supportedExecutionModes(b),
				"effortLevels":        effortLevels,
				"thinkingLevels":      thinkingLevels,
				"fastMode":            fast,
				"fastModelConvention": convention,
			}, nil
		},
		"get_usage": func(c *call) (any, error) {
			filter := asciiLower(strings.TrimSpace(c.args.strOr("backend", "all")))
			switch filter {
			case "all", "claude", "codex", "grok", "opencode":
			default:
				return nil, invalidParams("backend must be one of claude, codex, grok, opencode, all (got '%s')", filter)
			}
			return usageSnapshots(c, filter), nil
		},
	})
}

func createSession(c *call) (any, error) {
	worktreeID, err := c.args.requireStr("worktreeId")
	if err != nil {
		return nil, err
	}
	// Fail fast when the worktree is inactive (create_session checks too).
	if err := ensureWorktreeNotArchived(c.rt, worktreeID); err != nil {
		return nil, err
	}
	path, err := resolveWorktreePath(c.rt, worktreeID)
	if err != nil {
		return nil, err
	}
	raw, err := dispatch(c.ctx, c.rt, "get_sessions", map[string]any{"worktreeId": worktreeID, "worktreePath": path, "includeMessageCounts": true})
	if err != nil {
		return nil, err
	}
	var sessions model.WorktreeSessions
	if err := remarshal(raw, &sessions); err != nil {
		return nil, err
	}
	base := map[string]any{"worktreeId": worktreeID, "worktreePath": path}
	reuse := selectReusableEmptySession(sessions, func(s *model.Session) bool {
		if registry.IsSessionActivelyManaged(s.ID) {
			return false
		}
		metadata, err := store.LoadMetadata(c.rt, s.ID)
		return metadataHasNoRuns(metadata, err)
	})
	if reuse != nil {
		sessionID := reuse.ID
		target := withKey(base, "sessionId", sessionID)
		if name, ok := c.args.str("name"); ok {
			if _, err := dispatch(c.ctx, c.rt, "rename_session", withKey(target, "newName", name)); err != nil {
				return nil, err
			}
		}
		if raw, ok := c.args.str("backend"); ok {
			b, err := normalizeBackendName(raw)
			if err != nil {
				return nil, err
			}
			if _, err := dispatch(c.ctx, c.rt, "set_session_backend", withKey(target, "backend", b)); err != nil {
				return nil, err
			}
		}
		// A default empty session can exist only in the index. Persist its
		// metadata before giving its id to MCP clients.
		if _, _, err := resolveSessionWorktree(c.rt, sessionID); err != nil {
			return nil, err
		}
		return dispatch(c.ctx, c.rt, "get_session", target)
	}
	payload := map[string]any{"worktreeId": worktreeID, "worktreePath": path}
	if name, ok := c.args.str("name"); ok {
		payload["name"] = name
	}
	if b, ok := c.args.str("backend"); ok {
		payload["backend"] = b
	}
	return dispatch(c.ctx, c.rt, "create_session", payload)
}

// remarshal decodes a dispatched result into a typed value.
func remarshal(v any, out any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// selectReusableEmptySession is an empty chat session to hand out instead
// of a new one: the active session when it qualifies, else the first that
// does.
func selectReusableEmptySession(sessions model.WorktreeSessions, check func(*model.Session) bool) *model.Session {
	reusable := func(s *model.Session) bool {
		return s.ArchivedAt == nil &&
			(s.PrimarySurface == nil || *s.PrimarySurface != "terminal") &&
			s.MessageCount != nil && *s.MessageCount == 0 &&
			len(s.QueuedMessages) == 0 &&
			check(s)
	}
	if sessions.ActiveSessionID != nil {
		for i := range sessions.Sessions {
			if s := &sessions.Sessions[i]; s.ID == *sessions.ActiveSessionID && reusable(s) {
				return s
			}
		}
	}
	for i := range sessions.Sessions {
		if s := &sessions.Sessions[i]; reusable(s) {
			return s
		}
	}
	return nil
}

// metadataHasNoRuns: a fresh default session has an index entry but no
// metadata file yet, so missing metadata counts as empty; a read error does
// not.
func metadataHasNoRuns(metadata *model.SessionMetadata, err error) bool {
	return err == nil && (metadata == nil || len(metadata.Runs) == 0)
}

func sendChatMessage(c *call) (any, error) {
	sessionID, err := c.args.requireStr("sessionId")
	if err != nil {
		return nil, err
	}
	message, err := c.args.requireStr("message")
	if err != nil {
		return nil, err
	}
	worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
	if err != nil {
		return nil, err
	}
	// Reject deleted sessions before the send starts, so agents get an error
	// now instead of a log line after "started".
	if err := ensureSessionCanRun(c.rt, sessionID, worktreeID); err != nil {
		return nil, err
	}
	if b := c.args.optionalStr("backend"); b != "" {
		if _, err := normalizeBackendName(b); err != nil {
			return nil, err
		}
	}
	for _, check := range []struct {
		key     string
		allowed []string
	}{{"executionMode", executionModes}, {"thinkingLevel", thinkingLevels}, {"effortLevel", effortLevels}} {
		if err := c.args.validateOptionalEnum(check.key, check.allowed); err != nil {
			return nil, err
		}
	}
	mode, err := sendExecutionMode(c, sessionID)
	if err != nil {
		return nil, err
	}
	// A chat caller gets the end of this run back as a queued message.
	origin := chatDelegationOrigin(c.rt, c.source, sessionID)
	if origin != nil {
		stops := queue.StopCount(origin.ID)
		if err := queue.Arm(c.rt, origin, sessionID, staysReadOnly(c.rt, origin.ID, sessionID, mode)); err != nil {
			return nil, invalidParams("%s", err.Error())
		}
		if err := checkNotStopped(c.rt, origin.ID, stops); err != nil {
			return nil, err
		}
	}
	var sessionName, worktreeName any
	if metadata, err := store.LoadMCPSessionMetadata(c.rt, sessionID); err == nil && metadata != nil {
		sessionName = metadata.Name
	}
	if data, err := loadProjects(c.rt); err == nil {
		if w := data.FindWorktree(worktreeID); w != nil {
			worktreeName = w.Name
		}
	}
	// No mcpConfig: the server enables the same MCP servers as a UI send.
	payload := map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path, "message": message, "defaultMcpConfig": true, "delegated": origin != nil}
	for _, key := range []string{"model", "backend", "customProfileName", "effortLevel", "thinkingLevel", "executionMode"} {
		if v, ok := c.args[key]; ok {
			payload[key] = v
		}
	}
	if mode != "" {
		payload["executionMode"] = mode
	}
	// The same path as the UI send (send_chat_message's argument parsing,
	// then backend.Send), in the background: the result reaches the caller
	// through the delegation report, not this response.
	go func(rt *core.Runtime, source string) {
		if _, err := dispatch(context.Background(), rt, "send_chat_message", payload); err != nil {
			log.Printf("Jean MCP send_chat_message (source=%s) failed: %v", source, err)
		}
	}(c.rt, c.source)
	return map[string]any{
		"sessionId":    sessionID,
		"status":       "started",
		"worktreeId":   worktreeID,
		"worktreePath": path,
		"sessionName":  sessionName,
		"worktreeName": worktreeName,
	}, nil
}

// staysReadOnly reports whether a follow-up to a read-only child of the same
// lead still gets the answer as a result: it runs in plan mode only to stay
// read-only. mode "" means the child's own selection.
func staysReadOnly(rt *core.Runtime, leadID, childID, mode string) bool {
	m, err := store.LoadMetadata(rt, childID)
	if err != nil || m == nil || m.DelegatedBy == nil || m.DelegatedBy.OriginSessionID != leadID || !m.DelegatedBy.ReadOnly {
		return false
	}
	if mode == "" && m.SelectedExecutionMode != nil {
		mode = *m.SelectedExecutionMode
	}
	return mode == "plan"
}

// checkNotStopped fails when the lead was stopped after stops was read. That
// stop can have missed children armed since then, so it stops them.
func checkNotStopped(rt *core.Runtime, leadID string, stops int) error {
	if queue.StopCount(leadID) == stops {
		return nil
	}
	if err := queue.CancelChildren(rt, leadID); err != nil {
		log.Printf("Jean MCP: stopping the children of %s failed: %v", leadID, err)
	}
	return invalidParams("This session was stopped. Nothing was started.")
}

// sessionMoveDeferred: a running session moves once its run ends, so a
// persistent MCP client does not have to wait.
func sessionMoveDeferred(running bool) bool { return running }

func moveSession(c *call) (any, error) {
	sessionID, err := c.args.requireStr("sessionId")
	if err != nil {
		return nil, err
	}
	target, err := c.args.requireStr("targetWorktreeId")
	if err != nil {
		return nil, err
	}
	source, _, err := resolveSessionWorktree(c.rt, sessionID)
	if err != nil {
		return nil, err
	}
	if source == target {
		return nil, invalidParams("Session already belongs to the target worktree")
	}
	if _, err := resolveWorktreePath(c.rt, target); err != nil {
		return nil, err
	}
	if err := ensureWorktreeNotArchived(c.rt, target); err != nil {
		return nil, err
	}
	metadata, err := store.LoadMetadata(c.rt, sessionID)
	if err != nil {
		return nil, internalErr("load_metadata: %s", err.Error())
	}
	if metadata == nil {
		return nil, invalidParams("Unknown sessionId: %s", sessionID)
	}
	if len(metadata.QueuedMessages) > 0 {
		return nil, invalidParams("Cannot move a session while it has queued messages")
	}
	result := map[string]any{"sessionId": sessionID, "sourceWorktreeId": source, "targetWorktreeId": target, "ok": true}
	if sessionMoveDeferred(registry.IsSessionActivelyManaged(sessionID)) {
		go deferredSessionMove(c.rt, sessionID, source, target, 100*time.Millisecond)
		result["status"] = "scheduled"
		return result, nil
	}
	if err := store.MoveSession(c.rt, source, target, sessionID); err != nil {
		return nil, err
	}
	c.rt.EmitCacheInvalidation("sub-sessions")
	result["status"] = "moved"
	return result, nil
}

// deferredSessionMove waits for the run to end, then moves the session
// unless the target worktree was archived meanwhile.
func deferredSessionMove(rt *core.Runtime, sessionID, source, target string, poll time.Duration) {
	for registry.IsSessionActivelyManaged(sessionID) {
		time.Sleep(poll)
	}
	if worktreeArchivedAt(rt, target) != nil {
		log.Printf("Deferred session move cancelled because target worktree is no longer active: session=%s target=%s", sessionID, target)
		return
	}
	if err := store.MoveSession(rt, source, target, sessionID); err != nil {
		log.Printf("Deferred session move failed: session=%s source=%s target=%s: %v", sessionID, source, target, err)
		return
	}
	store.EmitSessionsCacheInvalidation(rt)
	rt.EmitCacheInvalidation("sub-sessions")
	log.Printf("Deferred session move completed: session=%s source=%s target=%s", sessionID, source, target)
}

func setSessionModel(c *call) (any, error) {
	sessionID, err := c.args.requireStr("sessionId")
	if err != nil {
		return nil, err
	}
	modelID, err := c.args.requireNonEmptyStr("model")
	if err != nil {
		return nil, err
	}
	b := inferBackendFromModel(modelID)
	if raw := c.args.optionalStr("backend"); raw != "" {
		if b, err = normalizeBackendName(raw); err != nil {
			return nil, err
		}
	}
	worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
	if err != nil {
		return nil, err
	}
	target := map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path}
	if _, err := dispatch(c.ctx, c.rt, "set_session_model", withKey(target, "model", modelID)); err != nil {
		return nil, err
	}
	if _, err := dispatch(c.ctx, c.rt, "set_session_backend", withKey(target, "backend", b)); err != nil {
		return nil, err
	}
	return map[string]any{"sessionId": sessionID, "model": modelID, "backend": b}, nil
}

func setSessionSettings(c *call) (any, error) {
	sessionID, err := c.args.requireStr("sessionId")
	if err != nil {
		return nil, err
	}
	worktreeID, path, err := resolveSessionWorktree(c.rt, sessionID)
	if err != nil {
		return nil, err
	}
	var backendName, modelID *string
	if raw := c.args.optionalStr("backend"); raw != "" {
		b, err := normalizeBackendName(raw)
		if err != nil {
			return nil, err
		}
		backendName = &b
	}
	if m := c.args.optionalStr("model"); m != "" {
		modelID = &m
	}
	fastMode, hasFastMode := c.args.boolean("fastMode")
	for _, check := range []struct {
		key     string
		allowed []string
	}{{"executionMode", executionModes}, {"thinkingLevel", thinkingLevels}, {"effortLevel", effortLevels}} {
		if err := c.args.validateOptionalEnum(check.key, check.allowed); err != nil {
			return nil, err
		}
	}
	if backendName == nil && modelID != nil {
		b := inferBackendFromModel(*modelID)
		backendName = &b
	}
	_, hasThinking := c.args["thinkingLevel"]
	_, hasEffort := c.args["effortLevel"]
	provider := c.args.optionalStr("provider")
	executionMode := c.args.optionalStr("executionMode")
	if lead, ok := callerExecutionMode(c.rt, c.source); ok && executionMode != "" {
		if err := checkExecutionMode(lead, executionMode); err != nil {
			return nil, err
		}
	}
	if backendName == nil && modelID == nil && !hasFastMode && provider == "" && !hasThinking && !hasEffort && executionMode == "" {
		return nil, invalidParams("At least one session setting is required")
	}
	if hasFastMode {
		current := modelID
		if current == nil {
			if sessions, err := store.LoadSessions(c.rt, worktreeID); err == nil {
				if s := sessions.FindSession(sessionID); s != nil {
					current = s.SelectedModel
				}
			}
		}
		if current == nil {
			return nil, invalidParams("fastMode requires a model or a session model")
		}
		base := strings.TrimSuffix(*current, "-fast")
		effective := inferBackendFromModel(base)
		if backendName != nil {
			effective = *backendName
		}
		_, codexFast := backend.SplitFastCodexModel(base + "-fast")
		supportsFast := (effective == "codex" && codexFast) || (effective == "claude" && strings.Contains(base, "opus"))
		if fastMode && !supportsFast {
			return nil, invalidParams("Fast mode is not supported for model %s", base)
		}
		next := base
		if fastMode {
			next = base + "-fast"
		}
		modelID = &next
	}

	target := map[string]any{"sessionId": sessionID, "worktreeId": worktreeID, "worktreePath": path}
	if modelID != nil {
		if _, err := dispatch(c.ctx, c.rt, "set_session_model", withKey(target, "model", *modelID)); err != nil {
			return nil, err
		}
	}
	if backendName != nil {
		if _, err := dispatch(c.ctx, c.rt, "set_session_backend", withKey(target, "backend", *backendName)); err != nil {
			return nil, err
		}
	}
	if provider != "" {
		if _, err := dispatch(c.ctx, c.rt, "set_session_provider", withKey(target, "provider", provider)); err != nil {
			return nil, err
		}
	}
	for _, level := range []struct {
		key, command string
		allowed      []string
	}{{"thinkingLevel", "set_session_thinking_level", thinkingLevels}, {"effortLevel", "set_session_effort_level", effortLevels}} {
		v, ok := c.args[level.key]
		if !ok {
			continue
		}
		s, isStr := v.(string)
		if !isStr || !contains(level.allowed, s) {
			return nil, invalidParams("Invalid %s: %v", level.key, v)
		}
		if _, err := dispatch(c.ctx, c.rt, level.command, withKey(target, level.key, s)); err != nil {
			return nil, err
		}
	}
	if executionMode != "" {
		if err := setSessionExecutionMode(c.rt, worktreeID, sessionID, executionMode); err != nil {
			return nil, err
		}
	}
	return map[string]any{"sessionId": sessionID, "model": modelID, "backend": backendName, "status": "updated"}, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// usageSnapshots reads the usage of each backend in filter; a failing
// backend is null with its error under "errors".
func usageSnapshots(c *call, filter string) map[string]any {
	result := map[string]any{}
	errs := map[string]any{}
	for _, b := range []string{"claude", "codex", "grok", "opencode"} {
		if filter != "all" && filter != b {
			continue
		}
		usage, err := dispatch(c.ctx, c.rt, "get_"+b+"_usage", map[string]any{})
		if err != nil {
			result[b] = nil
			errs[b] = err.Error()
			continue
		}
		result[b] = usage
	}
	if len(errs) > 0 {
		result["errors"] = errs
	}
	return result
}
