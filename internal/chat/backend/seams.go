package backend

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// Seams between the orchestrator slices. In Rust, commands.rs, naming.rs,
// delegation.rs and wakeup.rs call each other freely, and backends call up
// into commands.rs. In Go each slice is its own package, so the calls that
// would form a cycle go through these seams. The owning package installs
// each one from init(); everyone else calls through them. See doc.go for the
// owners.

// Queue is the session queue and its producers: queue drains, delegation
// reports, and wakeups. The internal/chat/queue package implements it.
type Queue interface {
	// TriggerQueueSteer drains the session's queued prompts into its live
	// turn, in the background. Backends call it once their turn can take
	// steering: Codex on turn/started, OpenCode once its session id is
	// known, Grok when its turn starts. worktreePath is "" when the backend
	// does not know it. Rust: trigger_{codex,opencode,grok}_queue_steer.
	TriggerQueueSteer(rt *core.Runtime, b model.Backend, worktreeID, worktreePath, sessionID string)
	// ScheduleWakeup persists a wakeup from a ScheduleWakeup tool call
	// (Claude). Rust: wakeup::schedule_from_tool_input.
	ScheduleWakeup(rt *core.Runtime, sessionID, worktreeID, toolCallID string, input json.RawMessage) error
	// DrainQueue sends the session's next queued prompt when the session is
	// idle, in the background. Rust: trigger_backend_queue_drain.
	DrainQueue(rt *core.Runtime, worktreeID, worktreePath, sessionID string)
	// ReportRunEnd records that a run of sessionID ended (errMsg nil on
	// success) on its armed delegation link. Rust: delegation::report_run_end.
	ReportRunEnd(rt *core.Runtime, sessionID string, errMsg *string)
}

// SendRequest is send_chat_message's arguments. nil pointers are Rust's None.
type SendRequest struct {
	SessionID               string
	WorktreeID              string
	WorktreePath            string
	Message                 string
	Model                   *string
	ExecutionMode           *string
	ThinkingLevel           *model.ThinkingLevel
	EffortLevel             *model.EffortLevel
	ParallelExecutionPrompt *string
	AILanguage              *string
	AllowedTools            []string // nil is None
	MCPConfig               *string
	ChromeEnabled           *bool
	CustomProfileName       *string
	Backend                 *string
	IncludeRecap            *bool
	// FromQueueDrain runs send_chat_message_inner: the turn only. The queue
	// drain reports the run end and starts the next drain itself. Every
	// other caller leaves it false (send_chat_message_checked).
	FromQueueDrain bool
}

// SendError is a failed send. The queue drain branches on Busy; UserTurn says
// what happened to the prompt. Rust: commands::SendError.
type SendError struct {
	Message  string
	UserTurn model.UserTurnOutcome
	// Busy: another send owns the session; retrying later can succeed.
	Busy bool
}

func (e *SendError) Error() string { return e.Message }

// SendFunc is send_chat_message. A failed send returns a *SendError.
type SendFunc func(ctx context.Context, rt *core.Runtime, req SendRequest) (model.ChatMessage, error)

// NamingRequest asks for a session and/or branch name from the first
// message. Rust: naming::NamingRequest.
type NamingRequest struct {
	SessionID           string
	WorktreeID          string
	WorktreePath        string
	FirstMessage        string
	Model               string
	ExistingBranchNames []string
	GenerateSessionName bool
	GenerateBranchName  bool
	CustomSessionPrompt *string
	CustomProfileName   *string
	BackendOverride     *string
	ReasoningEffort     *string
}

var (
	seamsMu sync.RWMutex
	queue   Queue
	sender  SendFunc
	namer   func(rt *core.Runtime, req NamingRequest)
)

// SetQueue installs the queue. internal/chat/queue calls it from init().
func SetQueue(q Queue) {
	seamsMu.Lock()
	queue = q
	seamsMu.Unlock()
}

// QueueService returns the installed queue. Until one is installed it
// returns a queue that logs and does nothing, and whose ScheduleWakeup
// fails.
func QueueService() Queue {
	seamsMu.RLock()
	defer seamsMu.RUnlock()
	if queue == nil {
		return missingQueue{}
	}
	return queue
}

// SetSender installs send_chat_message. internal/chat calls it from init().
func SetSender(fn SendFunc) {
	seamsMu.Lock()
	sender = fn
	seamsMu.Unlock()
}

// ErrNoSender is returned by Send before internal/chat installed a sender.
var ErrNoSender = errors.New("chat send is not available")

// Send runs send_chat_message through the installed sender.
func Send(ctx context.Context, rt *core.Runtime, req SendRequest) (model.ChatMessage, error) {
	seamsMu.RLock()
	fn := sender
	seamsMu.RUnlock()
	if fn == nil {
		return model.ChatMessage{}, ErrNoSender
	}
	return fn(ctx, rt, req)
}

// SetNamer installs naming::spawn_naming_task. internal/chat/naming calls it
// from init().
func SetNamer(fn func(rt *core.Runtime, req NamingRequest)) {
	seamsMu.Lock()
	namer = fn
	seamsMu.Unlock()
}

// SpawnNaming starts naming in the background. Without a namer it logs and
// returns: the session keeps its name.
func SpawnNaming(rt *core.Runtime, req NamingRequest) {
	seamsMu.RLock()
	fn := namer
	seamsMu.RUnlock()
	if fn == nil {
		log.Printf("chat: no namer installed, session %s keeps its name", req.SessionID)
		return
	}
	fn(rt, req)
}

// ErrNoQueue is returned by ScheduleWakeup before a queue is installed.
var ErrNoQueue = errors.New("chat queue is not available")

type missingQueue struct{}

func (missingQueue) TriggerQueueSteer(_ *core.Runtime, b model.Backend, _, _, sessionID string) {
	log.Printf("chat: no queue installed, %s steer drain skipped for session %s", b, sessionID)
}

func (missingQueue) ScheduleWakeup(*core.Runtime, string, string, string, json.RawMessage) error {
	return ErrNoQueue
}

func (missingQueue) DrainQueue(_ *core.Runtime, _, _, sessionID string) {
	log.Printf("chat: no queue installed, drain skipped for session %s", sessionID)
}

func (missingQueue) ReportRunEnd(*core.Runtime, string, *string) {}
