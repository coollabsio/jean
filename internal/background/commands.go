package background

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
	"github.com/coollabsio/jean/internal/server"
)

// Dispatch arms "Background Tasks" in jean-core/src/http_server/dispatch.rs,
// with the per-connection handling of jean-core/src/http_server/websocket.rs,
// and the bodies of jean-core/src/background_tasks/commands.rs.

// manager is the process-wide task manager. Commands update its state at any
// time; the loops run between the start and stop hooks.
var manager = newManager(defaultTiming, defaultPollers)

func init() {
	core.OnStart(func(rt *core.Runtime) { manager.start(rt) })
	core.OnStop(func(*core.Runtime) { manager.stop() })
	// Runs after the connection's queued ordered commands, so a pending
	// active-worktree update cannot re-add the closed client (Rust
	// websocket.rs awaits ordered_dispatch_tail before remove_client).
	server.OnClientDisconnect(func(c core.ClientID) { manager.RemoveClient(c) })

	register("set_app_focus_state", setAppFocusState)
	register("set_active_worktree_for_polling", setActiveWorktreeForPolling)
	register("trigger_immediate_git_poll", func(context.Context, *core.Runtime, fields) error {
		manager.TriggerImmediatePoll()
		return nil
	})
	register("trigger_immediate_remote_poll", func(context.Context, *core.Runtime, fields) error {
		manager.TriggerImmediateRemotePoll()
		return nil
	})
	register("set_all_worktrees_for_polling", setAllWorktreesForPolling)
	register("set_pr_worktrees_for_polling", setPRWorktreesForPolling)
}

// RefreshPRStatusAfterPush refreshes a worktree's PR status, conflict state
// included, after a push (Rust refresh_pr_status_after_push). Returns at once.
func RefreshPRStatusAfterPush(rt *core.Runtime, worktreeID, worktreePath string, prNumber uint32, prURL string) {
	manager.refreshPRStatusAfterPush(rt, worktreeID, worktreePath, prNumber, prURL)
}

// fields is the arguments object, one raw value per (camelCase) key.
type fields map[string]json.RawMessage

// register adds a command returning null. Arguments are read with field and
// optField, which give dispatch.rs's from_field/from_field_opt errors.
func register(name string, fn func(context.Context, *core.Runtime, fields) error) {
	core.Register(name, func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var args fields
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("Invalid arguments for %s: %w", name, err)
			}
		}
		return nil, fn(ctx, rt, args)
	})
}

// field is from_field: "Missing field: <key>" when absent.
func field[T any](args fields, key string) (T, error) {
	var v T
	raw, ok := args[key]
	if !ok {
		return v, fmt.Errorf("Missing field: %s", key)
	}
	if string(raw) == "null" {
		return v, fmt.Errorf("Invalid field '%s': invalid type: null", key)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("Invalid field '%s': %w", key, err)
	}
	return v, nil
}

// optField is from_field_opt: nil when absent or null.
func optField[T any](args fields, key string) (*T, error) {
	raw, ok := args[key]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	v := new(T)
	if err := json.Unmarshal(raw, v); err != nil {
		return nil, fmt.Errorf("Invalid field '%s': %w", key, err)
	}
	return v, nil
}

// client is the caller: the desktop window, or one WebSocket connection.
func client(ctx context.Context) core.ClientID {
	if c := core.ClientFrom(ctx); c != "" {
		return c
	}
	return nativeClient
}

func setAppFocusState(ctx context.Context, _ *core.Runtime, args fields) error {
	focused, err := field[bool](args, "focused")
	if err != nil {
		return err
	}
	c := client(ctx)
	manager.SetClientFocus(c, focused)
	return nil
}

func setActiveWorktreeForPolling(ctx context.Context, rt *core.Runtime, args fields) error {
	id, err := optField[string](args, "worktreeId")
	if err != nil {
		return err
	}
	path, err := optField[string](args, "worktreePath")
	if err != nil {
		return err
	}
	base, err := optField[string](args, "baseBranch")
	if err != nil {
		return err
	}
	prNumber, err := optField[uint32](args, "prNumber")
	if err != nil {
		return err
	}
	prURL, err := optField[string](args, "prUrl")
	if err != nil {
		return err
	}

	var info *projects.ActiveWorktreeInfo
	if id != nil && path != nil && base != nil && !projects.IsServerWorktree(rt, *id) {
		w := statusInfo(statusContexts(rt)[*id], *id, *path, *base)
		w.PRNumber, w.PRURL = prNumber, prURL
		info = &w
	}
	c := client(ctx)
	manager.SetActiveWorktree(c, info)
	return nil
}

// allWorktreeInfo is Rust AllWorktreeInfo (camelCase, every field required).
type allWorktreeInfo struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	BaseBranch   string `json:"baseBranch"`
}

func (w *allWorktreeInfo) UnmarshalJSON(data []byte) error {
	type plain allWorktreeInfo
	if err := requireKeys(data, "worktreeId", "worktreePath", "baseBranch"); err != nil {
		return err
	}
	return json.Unmarshal(data, (*plain)(w))
}

// prWorktreeInfo is Rust PrWorktreeInfo (camelCase, every field required).
type prWorktreeInfo struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	BaseBranch   string `json:"baseBranch"`
	PRNumber     uint32 `json:"prNumber"`
	PRURL        string `json:"prUrl"`
}

func (w *prWorktreeInfo) UnmarshalJSON(data []byte) error {
	type plain prWorktreeInfo
	if err := requireKeys(data, "worktreeId", "worktreePath", "baseBranch", "prNumber", "prUrl"); err != nil {
		return err
	}
	return json.Unmarshal(data, (*plain)(w))
}

// requireKeys gives serde's "missing field `x`" for an absent struct field.
func requireKeys(data []byte, keys ...string) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return err
	}
	for _, k := range keys {
		if _, ok := obj[k]; !ok {
			return fmt.Errorf("missing field `%s`", k)
		}
	}
	return nil
}

func setAllWorktreesForPolling(_ context.Context, rt *core.Runtime, args fields) error {
	worktrees, err := field[[]allWorktreeInfo](args, "worktrees")
	if err != nil {
		return err
	}
	contexts := statusContexts(rt)
	servers := projects.ServerWorktreeIDs(rt)
	infos := []projects.ActiveWorktreeInfo{}
	for _, w := range worktrees {
		if servers[w.WorktreeID] {
			continue
		}
		infos = append(infos, statusInfo(contexts[w.WorktreeID], w.WorktreeID, w.WorktreePath, w.BaseBranch))
	}
	manager.SetAllWorktrees(infos)
	return nil
}

func setPRWorktreesForPolling(_ context.Context, rt *core.Runtime, args fields) error {
	worktrees, err := field[[]prWorktreeInfo](args, "worktrees")
	if err != nil {
		return err
	}
	contexts := statusContexts(rt)
	infos := []projects.ActiveWorktreeInfo{}
	for _, w := range worktrees {
		info := statusInfo(contexts[w.WorktreeID], w.WorktreeID, w.WorktreePath, w.BaseBranch)
		info.PRNumber, info.PRURL = &w.PRNumber, &w.PRURL
		infos = append(infos, info)
	}
	manager.SetPRWorktrees(infos)
	return nil
}

// statusContext holds the persisted bits of a worktree that its git status
// needs (Rust WorktreeStatusContext).
type statusContext struct {
	prPushRemote, prPushBranch, baseRemote *string
}

// statusContexts maps worktree id to its status context; empty when the
// projects data cannot be read.
func statusContexts(rt *core.Runtime) map[string]statusContext {
	out := map[string]statusContext{}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return out
	}
	for _, w := range data.Worktrees {
		out[w.ID] = statusContext{prPushRemote: w.PRPushRemote, prPushBranch: w.PRPushBranch, baseRemote: w.BaseRemote}
	}
	return out
}

func statusInfo(sc statusContext, id, path, base string) projects.ActiveWorktreeInfo {
	return projects.ActiveWorktreeInfo{
		WorktreeID:   id,
		WorktreePath: path,
		BaseBranch:   base,
		BaseRemote:   sc.baseRemote,
		PRPushRemote: sc.prPushRemote,
		PRPushBranch: sc.prPushBranch,
	}
}
