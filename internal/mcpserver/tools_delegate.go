package mcpserver

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// delegate_task: one call starts a child session per target. Every child is
// created and linked before the first one runs, so the lead gets one update
// when the last child ends.

const (
	maxDelegateTargets = 5
	// Below the 120 s response limit of the stdio proxy.
	delegateWorktreeTimeout = 60 * time.Second
	// A slow creation (large checkout, fetch) can end long after the call.
	delegateUndoTimeout  = 10 * time.Minute
	delegateReplyNote    = "\n\n---\nAnother Jean session sent this task. Your final message goes back to it as the result, so put the complete answer there."
	delegateReadOnlyNote = " Work read-only: do not change files. Answer directly; do not write an implementation plan unless the task asks for one."
)

func init() {
	registerTools(map[string]toolFunc{"delegate_task": delegateTask})
}

type delegateTarget struct {
	backend, model, effort, thinking string
}

// label names the target in the child's session name.
func (t delegateTarget) label() string {
	if t.model != "" {
		return t.model
	}
	return t.backend
}

// delegateChild is one prepared child session.
type delegateChild struct {
	sessionID, name, backend, model, mode string
	worktreeID, worktreePath              string
	ownWorktree                           bool
}

func delegateTask(c *call) (any, error) {
	task, err := c.args.requireNonEmptyStr("task")
	if err != nil {
		return nil, err
	}
	targets, err := parseDelegateTargets(c)
	if err != nil {
		return nil, err
	}
	isolation := c.args.optionalStr("isolation")
	if err := c.args.validateOptionalEnum("isolation", []string{"shared", "worktree"}); err != nil {
		return nil, err
	}
	requested := c.args.optionalStr("executionMode")
	if err := c.args.validateOptionalEnum("executionMode", executionModes); err != nil {
		return nil, err
	}
	lead := chatDelegationOrigin(c.rt, c.source, "")
	if lead == nil {
		return nil, invalidParams("delegate_task works only from a Jean chat session. Use create_session and send_chat_message.")
	}
	// Read first: a stop while the children are created must reach them.
	stops := queue.StopCount(lead.ID)
	if err := queue.CheckDepth(lead); err != nil {
		return nil, invalidParams("%s", err.Error())
	}
	leadMode, _ := callerExecutionMode(c.rt, c.source)
	wanted := leadMode
	if requested != "" {
		if err := checkExecutionMode(leadMode, requested); err != nil {
			return nil, err
		}
		wanted = requested
	}
	ownWorktrees := isolation == "worktree"
	if !ownWorktrees && len(targets) > 1 {
		// Agents that edit the same files at the same time break each other.
		if requested != "" && requested != "plan" {
			return nil, invalidParams("Two or more targets in the shared worktree are read-only. Omit executionMode, or set isolation to \"worktree\" so each child can edit.")
		}
		wanted = "plan"
	}
	if err := ensureWorktreeNotArchived(c.rt, lead.WorktreeID); err != nil {
		return nil, err
	}

	var children []delegateChild
	fail := func(err error) (any, error) {
		undoDelegation(c, children)
		return nil, err
	}
	for range targets {
		child := delegateChild{worktreeID: lead.WorktreeID}
		if ownWorktrees {
			if child, err = createDelegateWorktree(c, lead.WorktreeID); err != nil {
				return fail(err)
			}
		} else if child.worktreePath, err = resolveWorktreePath(c.rt, lead.WorktreeID); err != nil {
			return fail(err)
		}
		children = append(children, child)
	}
	deadline := time.Now().Add(delegateWorktreeTimeout)
	name := delegateName(c.args.optionalStr("name"), task)
	for i, target := range targets {
		child := &children[i]
		if child.ownWorktree {
			ready, err := waitForWorktreeReady(c, child.worktreeID, time.Until(deadline), 500*time.Millisecond)
			if err != nil {
				return fail(err)
			}
			if child.worktreePath, err = requireValueStr(ready, "path"); err != nil {
				return fail(err)
			}
		}
		child.name = name + " · " + target.label()
		child.mode = capExecutionMode(leadMode, target.backend, wanted)
		if err := createDelegateSession(c, child, target); err != nil {
			return fail(err)
		}
	}
	for _, child := range children {
		if err := queue.Arm(c.rt, lead, child.sessionID, child.mode == "plan"); err != nil {
			return fail(invalidParams("%s", err.Error()))
		}
	}
	if err := checkNotStopped(c.rt, lead.ID, stops); err != nil {
		return fail(err)
	}

	started := make([]any, len(children))
	for i, child := range children {
		message := task + delegateReplyNote
		if child.mode == "plan" {
			message += delegateReadOnlyNote
		}
		go runDelegate(c.rt, child, message)
		started[i] = map[string]any{
			"sessionId": child.sessionID, "name": child.name, "backend": child.backend, "model": child.model,
			"executionMode": child.mode, "worktreeId": child.worktreeID, "worktreePath": child.worktreePath,
		}
	}
	return map[string]any{
		"status":   "started",
		"children": started,
		"next":     "End your turn now. Do not poll. Jean sends you one message with all the results when the last child ends.",
	}, nil
}

func parseDelegateTargets(c *call) ([]delegateTarget, error) {
	raw, _ := c.args["targets"].([]any)
	if len(raw) == 0 || len(raw) > maxDelegateTargets {
		return nil, invalidParams("'targets' must list 1 to %d targets, each with a backend or a model", maxDelegateTargets)
	}
	targets := make([]delegateTarget, len(raw))
	for i, item := range raw {
		obj, _ := item.(map[string]any)
		a := args(obj)
		t := delegateTarget{model: a.optionalStr("model"), effort: a.optionalStr("effortLevel"), thinking: a.optionalStr("thinkingLevel")}
		if err := a.validateOptionalEnum("effortLevel", effortLevels); err != nil {
			return nil, err
		}
		if err := a.validateOptionalEnum("thinkingLevel", thinkingLevels); err != nil {
			return nil, err
		}
		b := a.optionalStr("backend")
		// "<backend>:<model>", as an @model mention gives it.
		if prefix, id, ok := strings.Cut(t.model, ":"); ok && id != "" {
			if named, err := normalizeBackendName(prefix); err == nil && (b == "" || b == named) {
				b, t.model = named, id
			}
		}
		switch {
		case b == "" && t.model == "":
			return nil, invalidParams("targets[%d] needs a backend or a model", i)
		case b == "":
			b = inferBackendFromModel(t.model)
		}
		var err error
		if t.backend, err = normalizeBackendName(b); err != nil {
			return nil, err
		}
		// A run takes its backend from the model id, so a mismatch would
		// silently run on another backend.
		if owner := runBackend(t.model, t.backend); owner != t.backend {
			return nil, invalidParams("targets[%d]: model %s belongs to backend %s, not %s", i, t.model, owner, t.backend)
		}
		for _, known := range model.Backends {
			if known.String() == t.backend {
				if err := backend.CheckEnabled(c.rt, known); err != nil {
					return nil, invalidParams("%s", err.Error())
				}
			}
		}
		targets[i] = t
	}
	return targets, nil
}

// delegateName is the given name, else the start of the task's first line.
func delegateName(name, task string) string {
	if name == "" {
		name, _, _ = strings.Cut(task, "\n")
	}
	if r := []rune(strings.TrimSpace(name)); len(r) > 40 {
		return strings.TrimSpace(string(r[:40])) + "…"
	}
	return strings.TrimSpace(name)
}

// createDelegateWorktree starts a worktree at the local tip of the lead's
// branch. The lead's uncommitted changes are not in it.
func createDelegateWorktree(c *call, leadWorktreeID string) (delegateChild, error) {
	lead, err := resolveWorktree(c.rt, leadWorktreeID)
	if err != nil {
		return delegateChild{}, err
	}
	created, err := dispatch(c.ctx, c.rt, "create_worktree", map[string]any{
		"projectId": lead.ProjectID, "baseBranch": lead.Branch, "fromLocalBase": true, "autoOpenInJean": false,
	})
	if err != nil {
		return delegateChild{}, err
	}
	id, err := requireValueStr(created, "id")
	return delegateChild{worktreeID: id, ownWorktree: true}, err
}

// createDelegateSession creates the child and saves its settings on the
// session, so its later turns keep them.
func createDelegateSession(c *call, child *delegateChild, target delegateTarget) error {
	base := map[string]any{"worktreeId": child.worktreeID, "worktreePath": child.worktreePath}
	create := withKey(withKey(base, "backend", target.backend), "background", true)
	created, err := dispatch(c.ctx, c.rt, "create_session", create)
	if err != nil {
		return err
	}
	if child.sessionID, err = requireValueStr(created, "id"); err != nil {
		return err
	}
	child.backend = target.backend
	child.model, _ = field(created, "selected_model").(string)
	base = withKey(base, "sessionId", child.sessionID)
	// Renaming also keeps auto-naming away from the name.
	settings := []struct{ command, key, value string }{
		{"rename_session", "newName", child.name},
		{"set_session_model", "model", target.model},
		{"set_session_effort_level", "effortLevel", target.effort},
		{"set_session_thinking_level", "thinkingLevel", target.thinking},
	}
	for _, s := range settings {
		if s.value == "" {
			continue
		}
		if _, err := dispatch(c.ctx, c.rt, s.command, withKey(base, s.key, s.value)); err != nil {
			return err
		}
	}
	if target.model != "" {
		child.model = target.model
	}
	return setSessionExecutionMode(c.rt, child.worktreeID, child.sessionID, child.mode)
}

// runDelegate sends the task. The result reaches the lead through the
// delegation report.
func runDelegate(rt *core.Runtime, child delegateChild, message string) {
	if _, err := dispatch(context.Background(), rt, "send_chat_message", map[string]any{
		"sessionId": child.sessionID, "worktreeId": child.worktreeID, "worktreePath": child.worktreePath,
		"message": message, "executionMode": child.mode, "defaultMcpConfig": true, "delegated": true,
	}); err != nil {
		log.Printf("Jean MCP delegate_task child %s failed: %v", child.sessionID, err)
	}
}

// undoDelegation removes what a failed call created. No child has run yet.
func undoDelegation(c *call, children []delegateChild) {
	ctx := context.WithoutCancel(c.ctx)
	for _, child := range children {
		command, payload := "", map[string]any{"worktreeId": child.worktreeID}
		switch {
		case child.ownWorktree:
			go removeDelegateWorktree(&call{ctx: ctx, rt: c.rt}, child.worktreeID)
			continue
		case child.sessionID != "":
			command = "close_session"
			payload["worktreePath"], payload["sessionId"] = child.worktreePath, child.sessionID
			// Unlink first: an armed link would hold back other updates.
			if err := store.WithExistingMetadataMut(c.rt, child.sessionID, func(m *model.SessionMetadata) { m.DelegatedBy = nil }); err != nil {
				log.Printf("Jean MCP delegate_task cleanup: %v", err)
			}
		default:
			continue
		}
		if _, err := dispatch(ctx, c.rt, command, payload); err != nil {
			log.Printf("Jean MCP delegate_task cleanup: %s %s: %v", command, child.worktreeID, err)
		}
	}
}

// removeDelegateWorktree deletes a worktree that can still be in creation:
// deleting it before Jean saved it does nothing.
func removeDelegateWorktree(c *call, worktreeID string) {
	if _, err := waitForWorktreeReady(c, worktreeID, delegateUndoTimeout, 500*time.Millisecond); err != nil {
		log.Printf("Jean MCP delegate_task cleanup: worktree %s was not created: %v", worktreeID, err)
		return
	}
	if _, err := dispatch(c.ctx, c.rt, "delete_worktree", map[string]any{"worktreeId": worktreeID}); err != nil {
		log.Printf("Jean MCP delegate_task cleanup: delete_worktree %s: %v", worktreeID, err)
	}
}
