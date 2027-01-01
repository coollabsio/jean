package mcpserver

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// delegate_task: one call starts a child session per target, with the shared
// task, its own task, or both. Every child is
// created and linked before the first one runs, so the lead gets one update
// when the last child ends.

const (
	maxDelegateTargets = 10
	// Below the 120 s response limit of the stdio proxy.
	delegateWorktreeTimeout = 60 * time.Second
	// A slow creation (large checkout, fetch) can end long after the call.
	delegateUndoTimeout  = 10 * time.Minute
	delegateReplyNote    = "\n\n---\nAnother Jean session sent this task. Your final message goes back to it as the result, so put the complete answer there."
	delegateFilesNote    = "\n\n## Your files\n\nChange only these files and folders:\n"
	delegateSharedNote   = "\n\nOther sessions change other files in this worktree at the same time. If your task needs a change outside your files, do not make it: put it in your result. Do not run a command that changes a whole worktree or repository, for example git stash, checkout, reset or commit, or a formatter on all files."
	delegateReadOnlyNote = " Work read-only: do not change files. Answer directly; do not write an implementation plan unless the task asks for one."
)

func init() {
	registerTools(map[string]toolFunc{"delegate_task": delegateTask})
}

type delegateTarget struct {
	backend, model, effort, thinking string
	// task is this child's own part, "" when it does only the shared task.
	task, name string
	// files are the only paths this child may change, slash-separated:
	// relative inside the worktree, absolute outside it.
	files []string
	// readOnly runs the child in plan mode.
	readOnly bool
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
	task := c.args.optionalStr("task")
	targets, err := parseDelegateTargets(c)
	if err != nil {
		return nil, err
	}
	for i, t := range targets {
		if task == "" && t.task == "" {
			return nil, invalidParams("targets[%d] has no work: set 'task', or a task on each target", i)
		}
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
	children, err := startDelegation(c, delegation{
		lead: lead, stops: stops, leadMode: leadMode, wanted: wanted, requested: requested,
		ownWorktrees: isolation == "worktree", task: task, name: c.args.optionalStr("name"), targets: targets,
	})
	if err != nil {
		return nil, err
	}
	started := make([]any, len(children))
	for i, child := range children {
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

// delegation is one batch of children of a lead: from the delegate_task tool,
// or from the user (start_parallel_tasks).
type delegation struct {
	lead *model.SessionMetadata
	// stops is queue.StopCount from before the batch.
	stops int
	// leadMode is the limit for every child, wanted the mode to use, and
	// requested the mode that the caller named, "" for none.
	leadMode, wanted, requested string
	ownWorktrees                bool
	// task and name are shared by all targets.
	task, name string
	targets    []delegateTarget
	// note is for the lead, see model.SessionDelegation.
	note string
	// beforeRun is called when all children are ready. Its error undoes them.
	beforeRun func([]delegateChild) error
}

// startDelegation creates and links all children, then starts them. After an
// error, no child has run and nothing is left.
func startDelegation(c *call, d delegation) ([]delegateChild, error) {
	lead, targets := d.lead, d.targets
	// Agents that edit the same files at the same time break each other.
	siblings := !d.ownWorktrees && len(targets) > 1
	leadPath, err := resolveWorktreePath(c.rt, lead.WorktreeID)
	if err != nil {
		return nil, err
	}
	resolveDelegateFiles(targets, leadPath)
	if err := checkSeparateFiles(targets, leadPath, d.ownWorktrees); err != nil {
		return nil, err
	}
	modes := make([]string, len(targets))
	for i, t := range targets {
		modes[i] = d.wanted
		if t.readOnly {
			modes[i] = "plan"
		}
		if siblings && len(t.files) == 0 {
			if d.requested != "" && d.requested != "plan" {
				return nil, invalidParams("targets[%d] has no files. Two or more targets in the shared worktree can edit only when each one lists its own files. List them, omit executionMode, or set isolation to \"worktree\".", i)
			}
			modes[i] = "plan"
		}
	}
	if err := ensureWorktreeNotArchived(c.rt, lead.WorktreeID); err != nil {
		return nil, err
	}

	var children []delegateChild
	fail := func(err error) ([]delegateChild, error) {
		undoDelegation(c, children)
		return nil, err
	}
	for range targets {
		child := delegateChild{worktreeID: lead.WorktreeID}
		if d.ownWorktrees {
			if child, err = createDelegateWorktree(c, lead.WorktreeID); err != nil {
				return fail(err)
			}
		} else {
			child.worktreePath = leadPath
		}
		children = append(children, child)
	}
	deadline := time.Now().Add(delegateWorktreeTimeout)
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
		child.name = target.sessionName(d.name, d.task) + " · " + target.label()
		child.mode = capExecutionMode(d.leadMode, target.backend, modes[i])
		if err := createDelegateSession(c, child, target); err != nil {
			return fail(err)
		}
	}
	for _, child := range children {
		if err := queue.Arm(c.rt, lead, child.sessionID, child.mode == "plan", d.note); err != nil {
			return fail(invalidParams("%s", err.Error()))
		}
	}
	if err := checkNotStopped(c.rt, lead.ID, d.stops); err != nil {
		return fail(err)
	}

	if d.beforeRun != nil {
		if err := d.beforeRun(children); err != nil {
			return fail(err)
		}
	}
	for i, child := range children {
		go runDelegate(c.rt, child, targets[i].message(d.task, child.mode == "plan", siblings))
	}
	return children, nil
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
		t := delegateTarget{
			model: a.optionalStr("model"), effort: a.optionalStr("effortLevel"), thinking: a.optionalStr("thinkingLevel"),
			task: a.optionalStr("task"), name: a.optionalStr("name"),
		}
		var err error
		if t.files, err = parseDelegateFiles(i, a["files"]); err != nil {
			return nil, err
		}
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

// parseDelegateFiles reads the files of targets[i]: paths without patterns,
// so that two lists can be compared.
func parseDelegateFiles(i int, raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, invalidParams("targets[%d]: 'files' must be a list of paths", i)
	}
	files := make([]string, len(items))
	for j, item := range items {
		file, _ := item.(string)
		file = strings.ReplaceAll(strings.TrimSpace(file), "\\", "/")
		if file == "" || strings.ContainsAny(file, "*?\n\r") {
			return nil, invalidParams("targets[%d]: %q is not a file or folder path. Patterns are not supported; name the folder.", i, file)
		}
		if file == "~" || strings.HasPrefix(file, "~/") {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, invalidParams("targets[%d]: %q: %s", i, file, err)
			}
			file = filepath.Join(home, file[1:])
		}
		files[j] = file
	}
	return files, nil
}

// resolveDelegateFiles makes paths inside the worktree relative, so that they
// also fit a child with its own worktree, and all other paths absolute.
func resolveDelegateFiles(targets []delegateTarget, worktree string) {
	for _, t := range targets {
		for i, file := range t.files {
			if !filepath.IsAbs(file) {
				file = filepath.Join(worktree, file)
			}
			if rel, err := filepath.Rel(worktree, file); err == nil && filepath.IsLocal(rel) {
				file = rel
			}
			t.files[i] = filepath.ToSlash(filepath.Clean(file))
		}
	}
}

// checkSeparateFiles fails when two targets list the same file, or a folder
// and something in it. Case is ignored, as macOS and Windows do. Children with
// their own worktree share only the files outside it.
func checkSeparateFiles(targets []delegateTarget, worktree string, ownWorktrees bool) error {
	inside := func(file, folder string) bool {
		file, folder = strings.ToLower(file), strings.ToLower(folder)
		return file == folder || strings.HasPrefix(file, strings.TrimSuffix(folder, "/")+"/")
	}
	shared := func(t delegateTarget) []string {
		var files []string
		for _, file := range t.files {
			if filepath.IsAbs(file) {
				files = append(files, file)
			} else if !ownWorktrees {
				files = append(files, filepath.ToSlash(filepath.Join(worktree, file)))
			}
		}
		return files
	}
	for i, a := range targets {
		for j, b := range targets[:i] {
			for _, x := range shared(a) {
				for _, y := range shared(b) {
					if inside(x, y) || inside(y, x) {
						return invalidParams("targets[%d] (%s) and targets[%d] (%s) overlap. Give each file to one target. For files in this worktree, you can also set isolation to \"worktree\".", j, y, i, x)
					}
				}
			}
		}
	}
	return nil
}

// message is the prompt of the child: the shared task, its own part, and
// its limits.
func (t delegateTarget) message(shared string, readOnly, siblings bool) string {
	text := shared
	switch {
	case shared == "":
		text = t.task
	case t.task != "":
		text += "\n\n## Your part\n\n" + t.task
	}
	if len(t.files) > 0 && !readOnly {
		text += delegateFilesNote + "- " + strings.Join(t.files, "\n- ")
		if siblings {
			text += delegateSharedNote
		}
	}
	text += delegateReplyNote
	if readOnly {
		text += delegateReadOnlyNote
	}
	return text
}

// sessionName is the target's name, else the start of its own task, else
// the shared name, else the start of the shared task.
func (t delegateTarget) sessionName(sharedName, sharedTask string) string {
	name := t.name
	for _, next := range []string{t.task, sharedName, sharedTask} {
		if name != "" {
			break
		}
		name, _, _ = strings.Cut(next, "\n")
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
