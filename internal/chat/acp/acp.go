// Package acp is the approval bridge for ACP agents (Grok, Kimi), including
// their detached hosts. Rust: chat/acp_permissions.rs.
//
// An ACP agent asks for a tool permission with session/request_permission.
// Decide answers it from the execution mode, or, in supervised and build
// modes for actions that need a human, records a pending request through the
// run's Scope and waits for respond_acp_permission. On Unix the request
// lives in the detached host process: the host writes the request and its
// resolution to the run log, the Jean tailer mirrors them into session
// metadata (HandleLogEvent), and respond_acp_permission sends the choice to
// the host socket. Off Unix the agent runs inside Jean and the reply goes
// straight to Reply.
//
// acp imports no backend: Grok and Kimi register their host senders with
// RegisterHostSender from init().
package acp

import (
	"encoding/json"
	"errors"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Log line types the approval bridge writes through Scope.Emit.
const (
	RequestEventType  = "jean_acp_permission_request"
	ResolvedEventType = "jean_acp_permission_resolved"
)

// EventPermissionsChanged tells clients to refetch get_acp_permission_requests.
const EventPermissionsChanged = "chat:acp_permissions_changed"

// approvalTimeout bounds how long Decide waits for the user (Rust: 600 s).
const approvalTimeout = 600 * time.Second

// Scope is the approval surface of one running turn. Rust keeps it in a
// thread-local set by scope()/attached_scope(); Go passes it explicitly. A
// nil *Scope means no approval surface: requests that need a human are
// cancelled.
type Scope struct {
	Backend model.Backend
	// Emit records one approval line (a RequestEventType or
	// ResolvedEventType object, serialized as Rust does).
	Emit func(line []byte) error
	// Cancelled reports that the turn stopped; a waiting request then ends
	// as cancelled.
	Cancelled func() bool
}

// AttachedScope is the scope of a turn whose agent runs inside Jean (no
// detached host: Windows). Approval lines go straight to session metadata,
// and the wait ends when pid is no longer the session's registered
// process. Rust: attached_scope (its is_cancelled checks
// registry::is_process_running; Go checks the session still owns pid).
func AttachedScope(rt *core.Runtime, sessionID, worktreeID, outputFile string, b model.Backend, isRunning func() bool) *Scope {
	runID := backend.RunIDFromOutputFile(outputFile)
	return &Scope{
		Backend: b,
		Emit: func(line []byte) error {
			var value map[string]any
			if err := json.Unmarshal(line, &value); err != nil {
				return err
			}
			_, err := HandleLogEvent(rt, sessionID, worktreeID, runID, value)
			return err
		},
		Cancelled: func() bool { return !isRunning() },
	}
}

// AutomaticallyAllowed reports whether mode approves the request without
// asking. Unknown actions must ask: an edit is never inferred from a shell
// command or a title. mode "" is Rust's None, which implements as build.
func AutomaticallyAllowed(mode string, params any) bool {
	switch mode {
	case "yolo":
		return true
	case "", "build":
		switch str(path(params, "toolCall", "kind")) {
		case "read", "search", "edit":
			return true
		}
	}
	return false
}

// Decide answers a session/request_permission request: an offered
// allow-once option, an explicit rejection, or cancellation. The result is
// the JSON-RPC result object. mode "" is Rust's None. Rust: decide.
func Decide(scope *Scope, mode string, params any) (map[string]any, error) {
	options, _ := path(params, "options").([]any)
	usable := false
	for _, option := range options {
		kind := str(path(option, "kind"))
		if isOnceOrReject(kind) || (mode == "yolo" && kind == "allow_always") {
			usable = true
			break
		}
	}
	if !usable {
		return cancelledOutcome(), nil
	}
	var selected string
	switch {
	case mode == "yolo":
		selected = optionID(options, "allow_once")
		if selected == "" {
			selected = optionID(options, "allow_always")
		}
	case AutomaticallyAllowed(mode, params):
		selected = optionID(options, "allow_once")
	case mode == "plan":
		selected = optionID(options, "reject_once")
		if selected == "" {
			selected = optionID(options, "reject_always")
		}
	default:
		var err error
		if selected, err = ask(scope, options, path(params, "toolCall")); err != nil {
			return nil, err
		}
	}
	if selected == "" {
		return cancelledOutcome(), nil
	}
	return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": selected}}, nil
}

func cancelledOutcome() map[string]any {
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

type pendingRequest struct {
	reply   chan string
	options []any
}

var (
	pendingMu sync.Mutex
	pending   = map[string]*pendingRequest{}
)

// ask records a pending request through scope and waits for Reply, the
// turn's cancellation, or the timeout. "" means no choice.
func ask(scope *Scope, options []any, tool any) (string, error) {
	if scope == nil {
		return "", nil
	}
	title, ok := path(tool, "title").(string)
	if !ok {
		title = "Tool execution"
	}
	kind, ok := path(tool, "kind").(string)
	if !ok {
		kind = "other"
	}
	offered := []any{}
	for _, option := range options {
		if isOnceOrReject(str(path(option, "kind"))) {
			offered = append(offered, option)
		}
	}
	requestID := core.NewUUID()
	request := map[string]any{
		"request_id": requestID,
		"backend":    scope.Backend.String(),
		"run_id":     "",
		"title":      title,
		"kind":       kind,
		"options":    offered,
	}
	reply := make(chan string, 1)
	pendingMu.Lock()
	pending[requestID] = &pendingRequest{reply: reply, options: offered}
	pendingMu.Unlock()

	selected, err := func() (string, error) {
		if err := emitLine(scope, map[string]any{"type": RequestEventType, "request": request}); err != nil {
			return "", err
		}
		deadline := time.After(approvalTimeout)
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		for {
			if scope.Cancelled != nil && scope.Cancelled() {
				return "", nil
			}
			select {
			case option := <-reply:
				return option, nil
			case <-deadline:
				return "", nil
			case <-tick.C:
			}
		}
	}()

	pendingMu.Lock()
	delete(pending, requestID)
	pendingMu.Unlock()
	if emitErr := emitLine(scope, map[string]any{"type": ResolvedEventType, "request_id": requestID}); emitErr != nil {
		return "", emitErr
	}
	return selected, err
}

// emitLine serializes value like serde_json (sorted keys) and hands it to
// the scope.
func emitLine(scope *Scope, value map[string]any) error {
	line, err := model.NewValue(value)
	if err != nil {
		return err
	}
	return scope.Emit(line)
}

// Reply delivers the user's choice to a request waiting in this process.
// Rust: reply.
func Reply(requestID, option string) error {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	request, ok := pending[requestID]
	if !ok {
		return errNotPending
	}
	if !allowedReply(request.options, option) {
		return errInvalidOption
	}
	select {
	case request.reply <- option:
		return nil
	default:
		// A choice is already queued and the waiter has not taken it yet.
		return errNotPending
	}
}

var (
	errNotPending    = errors.New("ACP approval is no longer pending")
	errInvalidOption = errors.New("Invalid ACP approval option")
)

// HandleLogEvent mirrors an approval line of run runID into session
// metadata and emits chat:acp_permissions_changed. It returns false for any
// other line. value is the decoded JSON line. Rust: handle_log_event.
func HandleLogEvent(rt *core.Runtime, sessionID, worktreeID, runID string, value map[string]any) (bool, error) {
	switch value["type"] {
	case RequestEventType:
		raw, err := json.Marshal(value["request"])
		if err != nil {
			return false, err
		}
		var request model.AcpPermissionRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			return false, err
		}
		request.RunID = runID
		err = store.WithExistingMetadataMut(rt, sessionID, func(metadata *model.SessionMetadata) {
			kept := metadata.PendingACPPermissionRequests[:0]
			duplicate := false
			for _, existing := range metadata.PendingACPPermissionRequests {
				if existing.RunID == runID {
					kept = append(kept, existing)
					duplicate = duplicate || existing.RequestID == request.RequestID
				}
			}
			if !duplicate {
				kept = append(kept, request)
			}
			metadata.PendingACPPermissionRequests = kept
		})
		if err != nil {
			return false, err
		}
	case ResolvedEventType:
		id, ok := value["request_id"].(string)
		if !ok {
			return false, errors.New("Missing ACP request id")
		}
		err := store.WithExistingMetadataMut(rt, sessionID, func(metadata *model.SessionMetadata) {
			kept := metadata.PendingACPPermissionRequests[:0]
			for _, request := range metadata.PendingACPPermissionRequests {
				if request.RequestID != id {
					kept = append(kept, request)
				}
			}
			metadata.PendingACPPermissionRequests = kept
		})
		if err != nil {
			return false, err
		}
	default:
		return false, nil
	}
	if err := rt.Emit(EventPermissionsChanged, permissionsChangedEvent{SessionID: sessionID, WorktreeID: worktreeID}); err != nil {
		log.Printf("Failed to emit %s event: %v", EventPermissionsChanged, err)
	}
	return true, nil
}

// permissionsChangedEvent is chat:acp_permissions_changed (Rust json!,
// sorted keys).
type permissionsChangedEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
}

// HostSender writes one command line to the detached host that runs runID of
// sessionID. appDataDir is the runtime's data dir.
type HostSender func(appDataDir, sessionID, runID, line string) error

var (
	hostSendersMu sync.RWMutex
	hostSenders   = map[model.Backend]HostSender{}
)

// RegisterHostSender installs the host socket sender of an ACP backend.
// Grok and Kimi call it from init().
func RegisterHostSender(b model.Backend, send HostSender) {
	hostSendersMu.Lock()
	defer hostSendersMu.Unlock()
	hostSenders[b] = send
}

func hostSender(b model.Backend) (HostSender, bool) {
	hostSendersMu.RLock()
	defer hostSendersMu.RUnlock()
	send, ok := hostSenders[b]
	return send, ok
}

// liveRun is the newest running or resumable run of the request's backend
// with the request's run id.
func liveRun(metadata *model.SessionMetadata, request *model.AcpPermissionRequest) *model.RunEntry {
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := &metadata.Runs[i]
		if (run.Status == model.RunRunning || run.Status == model.RunResumable) &&
			run.RunID == request.RunID && run.Backend != nil && *run.Backend == request.Backend {
			return run
		}
	}
	return nil
}

// GetRequests returns the session's pending approvals whose run is still
// live. Rust: get_requests.
func GetRequests(rt *core.Runtime, sessionID string) ([]model.AcpPermissionRequest, error) {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return nil, err
	}
	if metadata == nil {
		return nil, errors.New("Session not found")
	}
	requests := []model.AcpPermissionRequest{}
	for i := range metadata.PendingACPPermissionRequests {
		if liveRun(metadata, &metadata.PendingACPPermissionRequests[i]) != nil {
			requests = append(requests, metadata.PendingACPPermissionRequests[i])
		}
	}
	return requests, nil
}

// Respond answers a pending approval with option. On Unix the choice goes to
// the run's detached host; elsewhere to the request waiting in this process.
// Rust: respond.
func Respond(rt *core.Runtime, sessionID, requestID, option string) error {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return errors.New("Session not found")
	}
	var request *model.AcpPermissionRequest
	for i := range metadata.PendingACPPermissionRequests {
		if metadata.PendingACPPermissionRequests[i].RequestID == requestID {
			request = &metadata.PendingACPPermissionRequests[i]
			break
		}
	}
	if request == nil {
		return errNotPending
	}
	if !allowedReply(request.Options, option) {
		return errInvalidOption
	}
	if !detachedHosts {
		return Reply(requestID, option)
	}
	run := liveRun(metadata, request)
	if run == nil {
		return errors.New("No running ACP turn")
	}
	send, ok := hostSender(request.Backend)
	if !ok {
		return errors.New("Unsupported ACP backend")
	}
	line, err := model.NewValue(map[string]any{"type": "permission_reply", "request_id": requestID, "option_id": option})
	if err != nil {
		return err
	}
	return send(rt.DataDir, sessionID, run.RunID, string(line)+"\n")
}

func isOnceOrReject(kind string) bool {
	return kind == "allow_once" || kind == "reject_once" || kind == "reject_always"
}

// allowedReply reports whether option is an offered allow-once or reject
// option. options are decoded JSON objects or model.Values.
func allowedReply[T any](options []T, option string) bool {
	for _, value := range options {
		object := asObject(value)
		if str(object["optionId"]) == option && isOnceOrReject(str(object["kind"])) {
			return true
		}
	}
	return false
}

func optionID(options []any, kind string) string {
	for _, option := range options {
		if str(path(option, "kind")) == kind {
			id, _ := path(option, "optionId").(string)
			return id
		}
	}
	return ""
}

// asObject returns a JSON object as a map: decoded maps as they are,
// model.Value decoded.
func asObject(value any) map[string]any {
	switch v := value.(type) {
	case map[string]any:
		return v
	case model.Value:
		object, _ := v.Any().(map[string]any)
		return object
	}
	return nil
}

// path walks object keys of decoded JSON; nil when a step is missing.
func path(value any, keys ...string) any {
	for _, key := range keys {
		object := asObject(value)
		if object == nil {
			return nil
		}
		value = object[key]
	}
	return value
}

func str(value any) string {
	s, _ := value.(string)
	return s
}

// detachedHosts is Rust's cfg(unix): ACP agents run in detached hosts
// everywhere but Windows.
var detachedHosts = runtime.GOOS != "windows"
