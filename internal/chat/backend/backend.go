package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Backend runs chat turns for one agent CLI or server. Every backend package
// implements it and registers it from init() with Register.
type Backend interface {
	// Run executes one turn and returns when it ends. It streams chat events
	// itself (Events), registers and unregisters its own process or cancel
	// state in internal/chat/registry, and writes the provider output to
	// req.OutputFile.
	//
	// ctx is cancelled when the user cancels a turn that has a cancel flag
	// (the orchestrator registers one for OpenCode). Backends
	// whose process the registry kills may ignore it.
	//
	// An error means the turn failed before it produced a response; its
	// text reaches the user. With the error, a backend that needs a
	// synthetic reply may return the partial reply it streamed; it is saved
	// in history. A turn the provider answered
	// with an error event returns a result with ErrorEmitted set.
	Run(ctx context.Context, rt *core.Runtime, req *TurnRequest) (*TurnResult, error)
}

// The capabilities below are implemented by some backends only. Callers find
// them with Capability.

// OneShotter runs one prompt with no chat session: naming, context
// summaries, PR/commit/review/release-notes content, checkpoint restores.
// Use RunOneShot, which falls back to Claude.
type OneShotter interface {
	OneShot(ctx context.Context, rt *core.Runtime, req OneShotRequest) (string, error)
}

// NamingOneShotter runs the naming prompt itself, retries included, when the
// backend's naming request differs from its OneShot. It returns the raw reply
// text; the naming package parses it.
type NamingOneShotter interface {
	NamingOneShot(ctx context.Context, rt *core.Runtime, req NamingRequest, prompt string) (string, error)
}

// Steerer injects text into the session's live turn. The steer_*_turn
// commands and the queue drains call it. It emits chat:steered
// (Events.Steered) after the backend accepted the text.
type Steerer interface {
	Steer(ctx context.Context, rt *core.Runtime, req SteerRequest) error
}

// Resumer re-attaches to a run that outlived Jean: it tails the run log or
// reconnects to the server, and keeps the run log and metadata up to date.
type Resumer interface {
	Resume(ctx context.Context, rt *core.Runtime, req ResumeRequest) (ResumeOutcome, error)
}

// DefaultModelResolver picks the model a new session inherits when the user
// selected none. Only Codex implements it.
type DefaultModelResolver interface {
	// ResolveInheritedModel returns nil when the backend has no better
	// answer than preferred.
	ResolveInheritedModel(ctx context.Context, rt *core.Runtime, preferred, customProvider *string) *string
}

// CodexApprovalResponder answers approvals that a non-Codex backend shows
// through the Codex command-approval UI. respond_codex_command_approval offers
// every response to it before it sends the response to Codex. Devin
// implements it (Devin rpc ids are in [1<<52, 1<<53)).
type CodexApprovalResponder interface {
	// RespondCodexApproval returns handled=false when rpcID is not one of its
	// requests.
	RespondCodexApproval(rt *core.Runtime, sessionID string, rpcID uint64, response json.RawMessage) (handled bool, err error)
}

// PermissionAsker shows a live tool-permission card and waits for the
// user's answer. The Jean MCP server calls it for Claude's
// --permission-prompt-tool in supervised mode, and for start_run_environment
// in sessions of every backend.
type PermissionAsker interface {
	// AskPermission returns false when the user denies or the run stops first.
	AskPermission(ctx context.Context, rt *core.Runtime, sessionID, worktreeID, toolName, toolUseID string, input json.RawMessage) bool
}

// HistoryRepairer rewrites the saved reply of finished runs that an older
// Jean saved incomplete, from what the backend's server still has. A session
// load starts it in the background; it emits a cache invalidation when a run
// changed. It must be safe to call on every load.
type HistoryRepairer interface {
	RepairHistory(rt *core.Runtime, sessionID string)
}

var (
	registryMu sync.RWMutex
	backends   = map[model.Backend]Backend{}
)

// Register installs the implementation of b. Call it once from the backend
// package's init(). A second registration of the same backend panics: two
// packages claim one backend.
func Register(b model.Backend, impl Backend) {
	if impl == nil {
		panic(fmt.Sprintf("backend: Register(%s) with nil implementation", b))
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := backends[b]; dup {
		panic(fmt.Sprintf("backend: %s registered twice", b))
	}
	backends[b] = impl
}

// Lookup returns the implementation of b, or an *UnavailableError when no
// package registered it.
func Lookup(b model.Backend) (Backend, error) {
	registryMu.RLock()
	impl, ok := backends[b]
	registryMu.RUnlock()
	if !ok {
		return nil, &UnavailableError{Backend: b}
	}
	return impl, nil
}

// Capability returns the implementation of b as T (one of the capability
// interfaces above). It returns an *UnavailableError when b is not
// registered and an *UnsupportedError when b does not implement T.
func Capability[T any](b model.Backend) (T, error) {
	var zero T
	impl, err := Lookup(b)
	if err != nil {
		return zero, err
	}
	capability, ok := impl.(T)
	if !ok {
		return zero, &UnsupportedError{Backend: b, Capability: fmt.Sprintf("%T", (*T)(nil))[1:]}
	}
	return capability, nil
}

// UnavailableError is returned for a backend no package registered. Its
// text is the "CLI not installed" message the user sees when the backend's
// CLI is missing.
type UnavailableError struct {
	Backend model.Backend
}

func (e *UnavailableError) Error() string {
	if msg, ok := unavailableMessages[e.Backend]; ok {
		return msg
	}
	return fmt.Sprintf("%s CLI not installed", e.Backend)
}

// The "not installed" error text per backend.
var unavailableMessages = map[model.Backend]string{
	model.BackendClaude:      "Claude CLI not installed",
	model.BackendCodex:       "Codex CLI not installed",
	model.BackendOpencode:    "OpenCode CLI not installed",
	model.BackendCursor:      "Cursor CLI not installed",
	model.BackendPi:          "PI CLI not installed",
	model.BackendCommandcode: "Command Code CLI not found. Install it with `npm install -g command-code`.",
	model.BackendGrok:        "Grok CLI not installed",
	model.BackendKimi:        "Kimi Code CLI not installed",
	model.BackendDevin:       "Devin CLI not installed",
	model.BackendAntigravity: "Antigravity CLI not installed",
	model.BackendMuse:        "Muse Code CLI not installed",
	model.BackendKiro:        "Kiro CLI not installed",
	model.BackendCopilot:     "Copilot CLI not installed",
}

// DisabledError is returned for a backend the user disabled in Settings.
type DisabledError struct {
	Backend model.Backend
}

func (e *DisabledError) Error() string {
	return fmt.Sprintf("The %s backend is disabled. Enable it in Settings → Backends.", e.Backend)
}

// CheckEnabled returns a *DisabledError when the user disabled b. Call it
// before Jean starts b's CLI for a chat turn or a one-shot.
func CheckEnabled(rt *core.Runtime, b model.Backend) error {
	if store.BackendDisabled(rt, b) {
		return &DisabledError{Backend: b}
	}
	return nil
}

// UnsupportedError is returned by Capability for a registered backend that
// lacks the capability.
type UnsupportedError struct {
	Backend    model.Backend
	Capability string
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s backend does not support %s", e.Backend, e.Capability)
}
