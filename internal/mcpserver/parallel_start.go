package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// start_parallel_tasks: the user starts the next steps of a recap without a
// turn of the lead. It is delegate_task with the user as the caller, so the
// mode of the composer is the limit and the lead gets the same update.

// parallelStartHeader marks the message in the lead's history. The frontend
// (session-update.ts) shows it as one line.
const parallelStartHeader = "[Jean started sub-sessions]"

// parallelBlockRe is the task list of a recap: the other tasks are not for
// this child.
var parallelBlockRe = regexp.MustCompile("(?ms)^```parallel[ \\t]*\n.*?^```[ \\t]*$")

func init() {
	core.Register("start_parallel_tasks", startParallelTasks)
}

// startParallelTasks returns the number of started children. 0 means that two
// tasks change the same file: the client then asks the lead to divide the work.
func startParallelTasks(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
	c := &call{ctx: ctx, rt: rt, args: parseArgs(raw)}
	sessionID, err := c.args.requireNonEmptyStr("sessionId")
	if err != nil {
		return nil, err
	}
	mode, err := c.args.requireNonEmptyStr("executionMode")
	if err != nil {
		return nil, err
	}
	if err := c.args.validateOptionalEnum("executionMode", executionModes); err != nil {
		return nil, err
	}
	targets, err := parseDelegateTargets(c)
	if err != nil {
		return nil, err
	}
	rawTargets, _ := c.args["targets"].([]any)
	for i := range targets {
		if targets[i].task == "" {
			return nil, invalidParams("targets[%d] has no task", i)
		}
		target, _ := rawTargets[i].(map[string]any)
		targets[i].readOnly, _ = target["readOnly"].(bool)
	}

	// The claim keeps a turn of the lead from starting in between.
	if registry.IsSessionActivelyManaged(sessionID) {
		return nil, fmt.Errorf("The session is working. Wait for the end of its turn.")
	}
	claim, ok := registry.TryAcquireSendClaim(sessionID)
	if !ok {
		return nil, fmt.Errorf("The session is working. Wait for the end of its turn.")
	}
	defer claim.Release()
	lead, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return nil, err
	}
	if lead == nil || lead.ArchivedAt != nil {
		return nil, invalidParams("Unknown or closed session: %s", sessionID)
	}
	stops := queue.StopCount(lead.ID)
	if err := queue.CheckDepth(lead); err != nil {
		return nil, err
	}
	path, err := resolveWorktreePath(rt, lead.WorktreeID)
	if err != nil {
		return nil, err
	}
	resolveDelegateFiles(targets, path)
	if checkSeparateFiles(targets, path, false) != nil {
		return map[string]any{"started": 0}, nil
	}
	background := leadContext(rt, lead.ID)
	for i := range targets {
		targets[i].task += background
	}

	children, err := startDelegation(c, delegation{
		lead: lead, stops: stops, leadMode: mode, wanted: mode, targets: targets, note: c.args.optionalStr("note"),
		beforeRun: func(children []delegateChild) error {
			text := parallelStartHeader
			for _, child := range children {
				text += "\n- " + child.name
			}
			return store.RecordUserAction(rt, lead.ID, text)
		},
	})
	if err != nil {
		return nil, err
	}
	store.EmitSessionsCacheInvalidation(rt)
	// A prompt that was queued during the claim found the session busy.
	claim.Release()
	backend.QueueService().DrainQueue(rt, lead.WorktreeID, path, lead.ID)
	return map[string]any{"started": len(children)}, nil
}

// leadContext gives a child the last message of the lead, which did not write
// the task for it.
func leadContext(rt *core.Runtime, leadID string) string {
	reply := strings.TrimSpace(parallelBlockRe.ReplaceAllString(queue.LastReply(rt, leadID), ""))
	if reply == "" {
		return ""
	}
	return "\n\n## Background\n\nThis task comes from the last message of another session, below. Use it to understand the task. Do only your task: other sessions do the rest.\n\n<last_message>\n" +
		reply + "\n</last_message>\n\nIf you need more facts, read that session with the Jean MCP tool read_session_messages, sessionId " + leadID + "."
}
