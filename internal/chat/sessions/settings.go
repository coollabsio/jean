package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// Session settings and UI state from jean-core/src/chat/commands.rs.

// UpdateSessionStateArgs are update_session_state's arguments. A nil field
// is not changed. Most "Option<Option<T>>" fields in Rust go through
// field_opt, which reads null as absent, so null leaves them unchanged too;
// only StatusOverride and Label tell null (clear) from absent.
type UpdateSessionStateArgs struct {
	WorktreeID   string `json:"worktreeId"`
	WorktreePath string `json:"worktreePath"`
	SessionID    string `json:"sessionId"`

	AnsweredQuestions                   *[]string                            `json:"answeredQuestions"`
	SubmittedAnswers                    *map[string]model.Value              `json:"submittedAnswers"`
	FixedFindings                       *[]string                            `json:"fixedFindings"`
	PendingPermissionDenials            *[]model.PermissionDenial            `json:"pendingPermissionDenials"`
	PendingCodexPermissionRequests      *[]model.CodexPermissionRequest      `json:"pendingCodexPermissionRequests"`
	PendingOpencodePermissionRequests   *[]model.OpenCodePermissionRequest   `json:"pendingOpencodePermissionRequests"`
	PendingCodexCommandApprovalRequests *[]model.CodexCommandApprovalRequest `json:"pendingCodexCommandApprovalRequests"`
	PendingCodexUserInputRequests       *[]model.CodexUserInputRequest       `json:"pendingCodexUserInputRequests"`
	PendingCodexMCPElicitationRequests  *[]model.CodexMcpElicitationRequest  `json:"pendingCodexMcpElicitationRequests"`
	PendingCodexDynamicToolCallRequests *[]model.CodexDynamicToolCallRequest `json:"pendingCodexDynamicToolCallRequests"`
	DeniedMessageContext                *model.DeniedMessageContext          `json:"deniedMessageContext"`
	IsReviewing                         *bool                                `json:"isReviewing"`
	WaitingForInput                     *bool                                `json:"waitingForInput"`
	WaitingForInputType                 *string                              `json:"waitingForInputType"`
	PlanFilePath                        *string                              `json:"planFilePath"`
	PendingPlanMessageID                *string                              `json:"pendingPlanMessageId"`
	ClearLabel                          *bool                                `json:"clearLabel"`
	ReviewResults                       *model.Value                         `json:"reviewResults"`
	EnabledMCPServers                   *[]string                            `json:"enabledMcpServers"`
	SelectedExecutionMode               *string                              `json:"selectedExecutionMode"`
	TableCheckedRows                    *map[string][]uint32                 `json:"tableCheckedRows"`
	HiddenTableChecklists               *[]string                            `json:"hiddenTableChecklists"`
	PinnedTables                        *[]model.PinnedTable                 `json:"pinnedTables"`
	SelectedPermissionMode              *string                              `json:"selectedPermissionMode"`

	// StatusOverride and Label: Set=false leaves the field, a nil Value
	// clears it.
	StatusOverride Optional[string]          `json:"-"`
	Label          Optional[model.LabelData] `json:"-"`

	rawStatusOverride json.RawMessage
	rawLabel          json.RawMessage
}

// Optional tells an absent field from an explicit null.
type Optional[T any] struct {
	Set   bool
	Value *T
}

// rawOptional captures a field's raw JSON so the command can report Rust's
// own parse errors for statusOverride and label.
type rawOptional struct {
	set bool
	raw json.RawMessage
}

func (r *rawOptional) UnmarshalJSON(data []byte) error {
	r.set = true
	r.raw = append(json.RawMessage(nil), data...)
	return nil
}

// UnmarshalJSON decodes everything but statusOverride and label, which it
// keeps raw for parse.
func (a *UpdateSessionStateArgs) UnmarshalJSON(data []byte) error {
	type plain UpdateSessionStateArgs
	var raw struct {
		*plain
		StatusOverride rawOptional `json:"statusOverride"`
		Label          rawOptional `json:"label"`
	}
	raw.plain = (*plain)(a)
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.StatusOverride.set {
		a.rawStatusOverride = raw.StatusOverride.raw
	}
	if raw.Label.set {
		a.rawLabel = raw.Label.raw
	}
	return nil
}

// parse reads statusOverride and label with the dispatch arm's rules and
// errors.
func (a *UpdateSessionStateArgs) parse() error {
	if a.rawStatusOverride != nil {
		a.StatusOverride.Set = true
		if string(a.rawStatusOverride) != "null" {
			var s string
			if err := json.Unmarshal(a.rawStatusOverride, &s); err != nil {
				return errors.New("Invalid status_override: expected string or null")
			}
			a.StatusOverride.Value = &s
		}
	}
	if a.rawLabel != nil {
		a.Label.Set = true
		if string(a.rawLabel) != "null" {
			var label model.LabelData
			if err := json.Unmarshal(a.rawLabel, &label); err != nil {
				return fmt.Errorf("Invalid label: %v", err)
			}
			a.Label.Value = &label
		}
	}
	return nil
}

var permissionPolicies = map[string]bool{"supervised": true, "build": true, "auto": true, "yolo": true}
var statusOverrides = map[string]bool{"idle": true, "review": true, "completed": true, "cancelled": true}

// UpdateSessionState writes the session's UI state (answered questions,
// pending approvals, review state, label, ...). Only the given fields
// change; a session that is already gone is skipped without error. A new
// permission mode is broadcast to every client. Emits the sessions
// invalidation, the single one for session state mutations (the dispatch
// arm emits another). Rust: update_session_state.
func UpdateSessionState(rt *core.Runtime, a UpdateSessionStateArgs) error {
	if a.SelectedPermissionMode != nil && !permissionPolicies[*a.SelectedPermissionMode] {
		return fmt.Errorf("Unsupported permission policy: %s", *a.SelectedPermissionMode)
	}
	err := store.WithSessionsMut(rt, a.WorktreeID, func(sessions *model.WorktreeSessions) error {
		s := sessions.FindSession(a.SessionID)
		if s == nil {
			return nil
		}
		if a.SelectedExecutionMode != nil {
			if err := store.ValidateExecutionPolicy(*a.SelectedExecutionMode, s.Backend); err != nil {
				return err
			}
		}
		setIf(&s.AnsweredQuestions, a.AnsweredQuestions)
		setIf(&s.SubmittedAnswers, a.SubmittedAnswers)
		setIf(&s.FixedFindings, a.FixedFindings)
		setIf(&s.PendingPermissionDenials, a.PendingPermissionDenials)
		setIf(&s.PendingCodexPermissionRequests, a.PendingCodexPermissionRequests)
		setIf(&s.PendingOpencodePermissionRequests, a.PendingOpencodePermissionRequests)
		setIf(&s.PendingCodexCommandApprovalRequests, a.PendingCodexCommandApprovalRequests)
		setIf(&s.PendingCodexUserInputRequests, a.PendingCodexUserInputRequests)
		setIf(&s.PendingCodexMCPElicitationRequests, a.PendingCodexMCPElicitationRequests)
		setIf(&s.PendingCodexDynamicToolCallRequests, a.PendingCodexDynamicToolCallRequests)
		if a.DeniedMessageContext != nil {
			s.DeniedMessageContext = a.DeniedMessageContext
		}
		if a.IsReviewing != nil {
			s.IsReviewing = *a.IsReviewing
			// Keep status_override in step with the legacy flag when a
			// caller only touches is_reviewing.
			if *a.IsReviewing {
				s.StatusOverride = core.Ptr("review")
			} else if s.StatusOverride != nil && *s.StatusOverride == "review" {
				s.StatusOverride = nil
			}
		}
		if a.StatusOverride.Set {
			if v := a.StatusOverride.Value; v != nil && !statusOverrides[*v] {
				return fmt.Errorf("Invalid status_override '%s'. Expected idle, review, completed, or cancelled.", *v)
			}
			s.StatusOverride = clonePtr(a.StatusOverride.Value)
			s.IsReviewing = s.StatusOverride != nil && *s.StatusOverride == "review"
		}
		setIf(&s.WaitingForInput, a.WaitingForInput)
		if a.WaitingForInputType != nil {
			s.WaitingForInputType = a.WaitingForInputType
		}
		if a.PlanFilePath != nil {
			s.PlanFilePath = a.PlanFilePath
		}
		if a.PendingPlanMessageID != nil {
			s.PendingPlanMessageID = a.PendingPlanMessageID
		}
		if a.Label.Set {
			s.Label = clonePtr(a.Label.Value)
		}
		if a.ClearLabel != nil && *a.ClearLabel {
			s.Label = nil
		}
		setIf(&s.ReviewResults, a.ReviewResults)
		if a.EnabledMCPServers != nil {
			log.Printf("Saving session MCP servers: %v for session %s", *a.EnabledMCPServers, a.SessionID)
			s.EnabledMCPServers = *a.EnabledMCPServers
		}
		if a.SelectedExecutionMode != nil {
			// Keep mid-turn Codex auto-approve in step with Jean's mode
			// (issue #328): Full access stops residual sandbox prompts of
			// the active turn at once.
			registry.SetCodexYoloAutoApprove(a.SessionID, *a.SelectedExecutionMode == "yolo")
			s.SetExecutionPolicy(a.SelectedExecutionMode)
		}
		if a.SelectedPermissionMode != nil {
			s.SelectedPermissionMode = core.Ptr(*a.SelectedPermissionMode)
		}
		setIf(&s.TableCheckedRows, a.TableCheckedRows)
		setIf(&s.HiddenTableChecklists, a.HiddenTableChecklists)
		setIf(&s.PinnedTables, a.PinnedTables)
		return nil
	})
	if err != nil {
		return err
	}
	if a.SelectedPermissionMode != nil {
		if err := BroadcastSessionSetting(rt, a.SessionID, "permissionMode", *a.SelectedPermissionMode); err != nil {
			return err
		}
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

func setIf[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

// BroadcastSessionSetting tells every client that a session setting
// (model, thinking level, execution mode, ...) changed, for live sync.
// Rust: broadcast_session_setting.
func BroadcastSessionSetting(rt *core.Runtime, sessionID, key, value string) error {
	log.Printf("broadcast_session_setting: session=%s key=%s value=%s", sessionID, key, value)
	return rt.Emit("session:setting-changed", map[string]string{"session_id": sessionID, "key": key, "value": value})
}

// withSession runs f on one session of a worktree, failing with "Session not
// found" when it is missing.
func withSession(rt *core.Runtime, worktreeID, sessionID string, f func(*model.Session) error) error {
	return store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		s := sessions.FindSession(sessionID)
		if s == nil {
			return errSessionNotFound(sessionID)
		}
		return f(s)
	})
}

// SetSessionModel selects a session's model. The backend resume id stays:
// the CLIs resume with the new model. Rust: set_session_model.
func SetSessionModel(rt *core.Runtime, worktreeID, sessionID, model_ string) error {
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		s.SelectedModel = &model_
		return nil
	})
}

// SetSessionThinkingLevel. Rust: set_session_thinking_level.
func SetSessionThinkingLevel(rt *core.Runtime, worktreeID, sessionID string, level model.ThinkingLevel) error {
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		s.SelectedThinkingLevel = &level
		return nil
	})
}

// SetSessionEffortLevel. Rust: set_session_effort_level.
func SetSessionEffortLevel(rt *core.Runtime, worktreeID, sessionID string, level model.EffortLevel) error {
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		s.SelectedEffortLevel = &level
		return nil
	})
}

// SetSessionProvider selects a custom CLI profile; nil clears it. Rust:
// set_session_provider.
func SetSessionProvider(rt *core.Runtime, worktreeID, sessionID string, provider *string) error {
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		s.SelectedProvider = clonePtr(provider)
		return nil
	})
}

// SetSessionBackend switches a session's backend; an unknown name is
// Claude. Rust: set_session_backend.
func SetSessionBackend(rt *core.Runtime, worktreeID, sessionID, name string) error {
	b, _ := backendByExactName(name)
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		s.Backend = b
		return nil
	})
}

// SetSessionDevinConfig saves an advertised Devin control for the next
// turn. Rust: set_session_devin_config.
func SetSessionDevinConfig(rt *core.Runtime, worktreeID, sessionID, configID, value string) error {
	if registry.ActivelyManagedSessions()[sessionID] {
		return errors.New("Wait for the Devin turn to finish before changing configuration")
	}
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		return s.SetDevinConfig(configID, value)
	})
}

// SetSessionDevinLocation picks local or cloud before a Devin session
// starts. Rust: set_session_devin_location.
func SetSessionDevinLocation(rt *core.Runtime, worktreeID, sessionID string, location model.DevinLocation) error {
	if registry.ActivelyManagedSessions()[sessionID] {
		return errors.New("Wait for the Devin turn to finish before changing location")
	}
	return withSession(rt, worktreeID, sessionID, func(s *model.Session) error {
		return s.SetDevinLocation(location)
	})
}

// DefaultModelForBackend is the preferences model of a backend, nil when it
// is blank. Rust: default_model_for_backend.
func DefaultModelForBackend(b model.Backend, prefs *preferences.AppPreferences) *string {
	if prefs == nil {
		return nil
	}
	m := map[model.Backend]string{
		model.BackendClaude:      prefs.SelectedModel,
		model.BackendCodex:       prefs.SelectedCodexModel,
		model.BackendOpencode:    prefs.SelectedOpencodeModel,
		model.BackendCursor:      prefs.SelectedCursorModel,
		model.BackendPi:          prefs.SelectedPiModel,
		model.BackendCommandcode: prefs.SelectedCommandcodeModel,
		model.BackendGrok:        prefs.SelectedGrokModel,
		model.BackendKimi:        prefs.SelectedKimiModel,
		model.BackendDevin:       prefs.SelectedDevinModel,
		model.BackendAntigravity: prefs.SelectedAntigravityModel,
		model.BackendMuse:        prefs.SelectedMuseModel,
	}[b]
	if strings.TrimSpace(m) == "" {
		return nil
	}
	return &m
}

// ResolveDefaultModelForBackend is the model a new session inherits: the
// preferences model, which Codex checks against the CLI account (with the
// default Codex provider). Rust: resolve_default_model_for_backend.
func ResolveDefaultModelForBackend(ctx context.Context, rt *core.Runtime, b model.Backend, prefs *preferences.AppPreferences) *string {
	preferred := DefaultModelForBackend(b, prefs)
	if b != model.BackendCodex {
		return preferred
	}
	resolver, err := backend.Capability[backend.DefaultModelResolver](b)
	if err != nil {
		log.Printf("Could not resolve inherited Codex model: %v", err)
		return preferred
	}
	var provider *string
	if prefs != nil {
		provider = prefs.DefaultCodexProvider
	}
	return resolver.ResolveInheritedModel(ctx, rt, preferred, provider)
}
