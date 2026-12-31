package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// Session command registrations. Each command's cache invalidation is here;
// the invalidations emitted inside the command bodies are in the exported
// functions.

func init() {
	core.CommandRequired("get_sessions", []string{"worktree_id", "worktree_path"}, func(_ context.Context, rt *core.Runtime, a struct {
		WorktreeID           string `json:"worktreeId"`
		IncludeMessageCounts *bool  `json:"includeMessageCounts"`
	}) (json.RawMessage, error) {
		return compact(GetSessions(rt, a.WorktreeID, a.IncludeMessageCounts != nil && *a.IncludeMessageCounts))
	})
	core.CommandRequired("list_sessions_summary", []string{"worktree_id", "worktree_path"}, func(_ context.Context, rt *core.Runtime, a worktreeArgs) (json.RawMessage, error) {
		return compact(ListSessionsSummary(rt, a.WorktreeID))
	})
	core.CommandRequired("get_session_status", []string{"session_id"}, func(_ context.Context, rt *core.Runtime, a sessionIDArgs) (json.RawMessage, error) {
		return compact(GetSessionStatus(rt, a.SessionID))
	})
	core.CommandRequired("get_run_states", nil, func(_ context.Context, rt *core.Runtime, a struct {
		SessionIDs *[]string `json:"sessionIds"`
	}) (json.RawMessage, error) {
		var ids []string
		if a.SessionIDs != nil {
			ids = *a.SessionIDs
			if ids == nil {
				ids = []string{}
			}
		}
		return compact(GetRunStates(rt, ids))
	})
	core.CommandRequired("list_all_sessions", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (json.RawMessage, error) {
		return compact(ListAllSessions(rt))
	})
	core.CommandRequired("list_unread_sessions", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (json.RawMessage, error) {
		return compact(ListUnreadSessions(rt))
	})
	core.CommandRequired("get_unread_session_count", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (int, error) {
		return GetUnreadSessionCount(rt)
	})
	core.CommandRequired("get_session", []string{"worktree_id", "worktree_path", "session_id"}, func(_ context.Context, rt *core.Runtime, a struct {
		sessionArgs
		Limit *uint32 `json:"limit"`
		historyDetail
	}) (json.RawMessage, error) {
		var limit *int
		if a.Limit != nil {
			n := int(*a.Limit)
			limit = &n
		}
		session, err := GetSession(rt, a.WorktreeID, a.WorktreePath, a.SessionID, limit)
		if err == nil {
			a.apply(session.Messages)
		}
		return compact(session, err)
	})
	core.CommandRequired("load_older_session_messages", []string{"session_id", "before_run_index", "limit"}, func(_ context.Context, rt *core.Runtime, a struct {
		SessionID      string `json:"sessionId"`
		BeforeRunIndex uint32 `json:"beforeRunIndex"`
		Limit          uint32 `json:"limit"`
		historyDetail
	}) (json.RawMessage, error) {
		loaded, err := LoadOlderSessionMessages(rt, a.SessionID, int(a.BeforeRunIndex), int(a.Limit))
		if err == nil {
			a.apply(loaded.Messages)
		}
		return compact(loaded, err)
	})
	core.CommandRequired("get_tool_call_output", []string{"session_id", "tool_call_id"}, func(_ context.Context, rt *core.Runtime, a struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
	}) (string, error) {
		return GetToolCallOutput(rt, a.SessionID, a.ToolCallID)
	})
	core.CommandRequired("get_subagent_tool_calls", []string{"session_id", "tool_call_id"}, func(_ context.Context, rt *core.Runtime, a struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
	}) (json.RawMessage, error) {
		return compact(GetSubagentToolCalls(rt, a.SessionID, a.ToolCallID))
	})
	core.CommandRequired("create_session", []string{"worktree_id", "worktree_path"}, func(ctx context.Context, rt *core.Runtime, a CreateSessionArgs) (json.RawMessage, error) {
		return compact(CreateSession(ctx, rt, a))
	})
	core.CommandRequired("rename_session", []string{"worktree_id", "worktree_path", "session_id", "new_name"}, func(_ context.Context, rt *core.Runtime, a struct {
		sessionArgs
		NewName string `json:"newName"`
	}) (any, error) {
		if err := RenameSession(rt, a.WorktreeID, a.SessionID, a.NewName); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("sessions")
		return nil, nil
	})
	core.CommandRequired("close_session", []string{"worktree_id", "worktree_path", "session_id"}, func(ctx context.Context, rt *core.Runtime, a sessionArgs) (*string, error) {
		return CloseSession(ctx, rt, a.WorktreeID, a.WorktreePath, a.SessionID)
	})
	core.CommandRequired("restore_session", []string{"worktree_id", "worktree_path", "session_id"}, func(_ context.Context, rt *core.Runtime, a struct {
		sessionArgs
		KeepActive bool `json:"keepActive"`
	}) (any, error) {
		return nil, RestoreSession(rt, a.WorktreeID, a.SessionID, a.KeepActive)
	})
	core.CommandRequired("reorder_sessions", []string{"worktree_id", "worktree_path", "session_ids"}, func(_ context.Context, rt *core.Runtime, a struct {
		WorktreeID string   `json:"worktreeId"`
		SessionIDs []string `json:"sessionIds"`
	}) (any, error) {
		if err := ReorderSessions(rt, a.WorktreeID, a.SessionIDs); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("sessions")
		return nil, nil
	})
	core.CommandRequired("set_active_session", []string{"worktree_id", "worktree_path", "session_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) (any, error) {
		return nil, SetActiveSession(rt, a.WorktreeID, a.SessionID)
	})
	core.CommandRequired("set_session_last_opened", []string{"session_id"}, func(_ context.Context, rt *core.Runtime, a sessionIDArgs) (any, error) {
		return nil, SetSessionLastOpened(rt, a.SessionID)
	})
	core.CommandRequired("set_sessions_last_opened_bulk", []string{"session_ids"}, func(_ context.Context, rt *core.Runtime, a struct {
		SessionIDs []string `json:"sessionIds"`
	}) (any, error) {
		return nil, SetSessionsLastOpenedBulk(rt, a.SessionIDs)
	})

	// Session settings. thinking/effort level emit nothing:
	// the frontend broadcasts them with broadcast_session_setting.
	settingCommand("set_session_model", []string{"model"}, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionModel(rt, a.WorktreeID, a.SessionID, raw.Model)
	}, true)
	settingCommand("set_session_thinking_level", []string{"thinking_level"}, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionThinkingLevel(rt, a.WorktreeID, a.SessionID, raw.ThinkingLevel)
	}, false)
	settingCommand("set_session_effort_level", []string{"effort_level"}, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionEffortLevel(rt, a.WorktreeID, a.SessionID, raw.EffortLevel)
	}, false)
	settingCommand("set_session_provider", nil, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionProvider(rt, a.WorktreeID, a.SessionID, raw.Provider)
	}, true)
	settingCommand("set_session_backend", []string{"backend"}, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionBackend(rt, a.WorktreeID, a.SessionID, raw.Backend)
	}, true)
	settingCommand("set_session_devin_config", []string{"config_id", "value"}, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionDevinConfig(rt, a.WorktreeID, a.SessionID, raw.ConfigID, raw.Value)
	}, true)
	settingCommand("set_session_devin_location", []string{"location"}, func(rt *core.Runtime, a sessionArgs, raw settingArgs) error {
		return SetSessionDevinLocation(rt, a.WorktreeID, a.SessionID, raw.Location)
	}, true)

	core.CommandRequired("update_session_state", []string{"worktree_id", "worktree_path", "session_id"}, func(_ context.Context, rt *core.Runtime, a UpdateSessionStateArgs) (any, error) {
		if err := a.parse(); err != nil {
			return nil, err
		}
		if err := UpdateSessionState(rt, a); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("sessions")
		return nil, nil
	})
	core.CommandRequired("broadcast_session_setting", []string{"session_id", "key", "value"}, func(_ context.Context, rt *core.Runtime, a struct {
		SessionID string `json:"sessionId"`
		Key       string `json:"key"`
		Value     string `json:"value"`
	}) (any, error) {
		return nil, BroadcastSessionSetting(rt, a.SessionID, a.Key, a.Value)
	})
	core.CommandRequired("get_session_debug_info", []string{"worktree_id", "worktree_path", "session_id"}, func(_ context.Context, rt *core.Runtime, a sessionArgs) (json.RawMessage, error) {
		return compact(GetSessionDebugInfo(rt, a.WorktreeID, a.SessionID))
	})

	core.CommandRequired("get_mcp_servers", nil, func(ctx context.Context, rt *core.Runtime, a mcpArgs) (json.RawMessage, error) {
		return compact(GetMCPServers(ctx, rt, a.backend(), a.WorktreePath), nil)
	})
	core.CommandRequired("check_mcp_health", nil, func(ctx context.Context, rt *core.Runtime, a mcpArgs) (json.RawMessage, error) {
		return compact(CheckMCPHealth(ctx, rt, a.backend(), a.WorktreePath))
	})
}

type worktreeArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
}

type sessionIDArgs struct {
	SessionID string `json:"sessionId"`
}

type sessionArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	SessionID    string `json:"sessionId"`
}

// settingArgs holds the value argument of every set_session_* command.
type settingArgs struct {
	Model         string              `json:"model"`
	ThinkingLevel model.ThinkingLevel `json:"thinkingLevel"`
	EffortLevel   model.EffortLevel   `json:"effortLevel"`
	Provider      *string             `json:"provider"`
	Backend       string              `json:"backend"`
	ConfigID      string              `json:"configId"`
	Value         string              `json:"value"`
	Location      model.DevinLocation `json:"location"`
}

type mcpArgs struct {
	Backend      *string `json:"backend"`
	WorktreePath string  `json:"worktreePath"`
}

func (a mcpArgs) backend() string {
	if a.Backend == nil {
		return ""
	}
	return *a.Backend
}

// settingCommand registers a set_session_* command. Its arguments are the
// session triple plus the setting's own fields (value), decoded only after
// the required check so a missing value fails with "Missing field".
func settingCommand(name string, value []string, fn func(*core.Runtime, sessionArgs, settingArgs) error, invalidate bool) {
	required := append([]string{"worktree_id", "worktree_path", "session_id"}, value...)
	core.CommandRequired(name, required, func(_ context.Context, rt *core.Runtime, a struct {
		sessionArgs
		settingArgs
	}) (any, error) {
		if err := fn(rt, a.sessionArgs, a.settingArgs); err != nil {
			return nil, err
		}
		if invalidate {
			rt.EmitCacheInvalidation("session", "sessions")
		}
		return nil, nil
	})
}

// compact encodes a result without HTML or U+2028 escaping, so session
// payloads keep the bytes earlier Jean versions sent.
func compact[T any](v T, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	data, err := model.MarshalCompact(v)
	if err != nil {
		return nil, fmt.Errorf("Serialization error: %w", err)
	}
	return data, nil
}

// historyDetail says what a client loads on demand. A client that sends
// neither flag gets the complete history.
type historyDetail struct {
	// Long text outputs come as previews (get_tool_call_output).
	PreviewToolOutputs bool `json:"previewToolOutputs"`
	// Subagent calls stay out (get_subagent_tool_calls).
	HoldBackSubagentCalls bool `json:"holdBackSubagentCalls"`
}

func (d historyDetail) apply(messages []model.ChatMessage) {
	for i := range messages {
		if d.HoldBackSubagentCalls {
			model.HoldBackSubagentCalls(&messages[i])
		}
		if d.PreviewToolOutputs {
			messages[i].ToolCalls = model.PreviewToolOutputs(messages[i].ToolCalls)
		}
	}
}

// TrimHistory leaves out what the app loads on demand.
func TrimHistory(messages []model.ChatMessage) {
	historyDetail{PreviewToolOutputs: true, HoldBackSubagentCalls: true}.apply(messages)
}

// validSessionID reports whether a session id stays inside sessions/data
// when it is joined into a path. An unchecked id such as "../x" would
// create and read directories outside the data dir. Commands
// treat an invalid id like an unknown session.
func validSessionID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00")
}
