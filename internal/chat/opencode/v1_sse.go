package opencode

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
)

// The shared 1.x event stream. OpenCode 1.x serves one global SSE stream per
// server instance (GET /event?directory=). Jean keeps one listener goroutine
// per working directory and routes each event to the turn subscribed to its
// OpenCode session.

const (
	v1SSEBaseReconnectDelay       = 250 * time.Millisecond
	v1SSEMaxReconnectDelay        = 5 * time.Second
	v1SSEShortLivedThreshold      = 2 * time.Second
	v1SSEMaxShortLivedDisconnects = 3
	v1SSEDisabledCooldown         = 60 * time.Second
	v1SSERetryDelay               = 500 * time.Millisecond
	// v1SSEIdleCheck is how often a connected listener checks that it still
	// has subscribers.
	v1SSEIdleCheck = 500 * time.Millisecond
)

// v1PartKind is what a tracked message part holds.
type v1PartKind int

const (
	v1PartOther v1PartKind = iota
	v1PartText
	v1PartReasoning
	v1PartTool
)

// v1TrackedPart is the streaming state of one message part. emittedLen is
// for text and reasoning; the tool fields for tool parts.
type v1TrackedPart struct {
	sessionID  string
	kind       v1PartKind
	emittedLen int

	toolCallID     string
	toolName       string
	emittedStarted bool
	// emittedInput is true once a tool_use with non-empty input went out.
	emittedInput bool
	lastOutput   *string
}

// v1AccumulatedBlock is a content block built from SSE events, keyed by
// part id for updates.
type v1AccumulatedBlock struct {
	partID string
	block  model.ContentBlock
}

// v1Subscriber is one running 1.x turn as the SSE listener sees it.
type v1Subscriber struct {
	em    emitter
	runID string
	// executionMode is the turn's mode, "" for none. Yolo auto-approves
	// permission asks (issue #625).
	executionMode string
	// ctx is the turn's cancel signal.
	ctx context.Context

	streamedAny atomic.Bool
	// turnStarted is set by the first streamed part. Steered prompt_async
	// injections wait for it so they never race the blocking /message POST.
	turnStarted atomic.Bool
	// sessionIdle is set by session.idle and cleared by any streamed part.
	sessionIdle atomic.Bool
	// steered is set once a prompt was steered into this run; only steered
	// runs wait for session.idle.
	steered atomic.Bool

	// forceAbort is closed when SSE sees a fatal upstream error. Distinct
	// from a user cancel so the run fails instead of being cancelled.
	forceAbort     chan struct{}
	forceAbortOnce sync.Once

	upstreamMu    sync.Mutex
	upstreamError *string

	mu      sync.Mutex
	tracked map[string]*v1TrackedPart
	// userMessages holds the ids of the session's user messages. OpenCode
	// sends message.part.updated for their parts too (the prompt text);
	// those parts are not reply output (issue #1024).
	userMessages map[string]bool
	blocks       []v1AccumulatedBlock
	toolCalls    []model.ToolCall
}

func newV1Subscriber(ctx context.Context, rt *core.Runtime, jeanSessionID, worktreeID, runID, executionMode string) *v1Subscriber {
	return &v1Subscriber{
		em:            newEmitter(rt, jeanSessionID, worktreeID),
		runID:         runID,
		executionMode: executionMode,
		ctx:           ctx,
		forceAbort:    make(chan struct{}),
		tracked:       map[string]*v1TrackedPart{},
		userMessages:  map[string]bool{},
	}
}

func (s *v1Subscriber) cancelled() bool { return s.ctx.Err() != nil }

func (s *v1Subscriber) setForceAbort() { s.forceAbortOnce.Do(func() { close(s.forceAbort) }) }

func (s *v1Subscriber) forceAborted() bool {
	select {
	case <-s.forceAbort:
		return true
	default:
		return false
	}
}

// takeUpstreamError returns and clears the recorded upstream error.
func (s *v1Subscriber) takeUpstreamError() (string, bool) {
	s.upstreamMu.Lock()
	defer s.upstreamMu.Unlock()
	if s.upstreamError == nil {
		return "", false
	}
	msg := *s.upstreamError
	s.upstreamError = nil
	return msg, true
}

// recordUpstreamError stores msg unless an error is already stored and
// reports whether one was.
func (s *v1Subscriber) recordUpstreamError(msg string) (alreadySet bool) {
	s.upstreamMu.Lock()
	defer s.upstreamMu.Unlock()
	if s.upstreamError != nil {
		return true
	}
	s.upstreamError = &msg
	return false
}

// noteStreamingActivity marks the turn started and the session busy. A
// steered prompt that makes the session busy again extends the run.
func (s *v1Subscriber) noteStreamingActivity() {
	s.turnStarted.Store(true)
	s.sessionIdle.Store(false)
}

func (s *v1Subscriber) findBlock(partID string) *v1AccumulatedBlock {
	for i := range s.blocks {
		if s.blocks[i].partID == partID {
			return &s.blocks[i]
		}
	}
	return nil
}

func (s *v1Subscriber) findToolCall(id string) *model.ToolCall {
	for i := range s.toolCalls {
		if s.toolCalls[i].ID == id {
			return &s.toolCalls[i]
		}
	}
	return nil
}

// accumulateText upserts a text block.
func (s *v1Subscriber) accumulateText(partID, text string) {
	if b := s.findBlock(partID); b != nil {
		b.block = model.TextBlock(text)
		return
	}
	s.blocks = append(s.blocks, v1AccumulatedBlock{partID: partID, block: model.TextBlock(text)})
}

// accumulateThinking upserts a thinking block.
func (s *v1Subscriber) accumulateThinking(partID, text string) {
	if b := s.findBlock(partID); b != nil {
		b.block = model.ThinkingBlock(text)
		return
	}
	s.blocks = append(s.blocks, v1AccumulatedBlock{partID: partID, block: model.ThinkingBlock(text)})
}

// accumulateTool adds a tool block and its call. A known part only takes a
// richer input (a fetched question replacing a placeholder).
func (s *v1Subscriber) accumulateTool(partID, toolCallID, toolName string, input any, value model.Value) {
	if s.findBlock(partID) != nil {
		if isNonEmptyObject(input) {
			if tc := s.findToolCall(toolCallID); tc != nil && !v1ValueIsNonEmptyObject(tc.Input) {
				tc.Input = value
			}
		}
		return
	}
	s.blocks = append(s.blocks, v1AccumulatedBlock{partID: partID, block: model.ToolUseBlock(toolCallID)})
	s.toolCalls = append(s.toolCalls, model.ToolCall{ID: toolCallID, Name: toolName, Input: value})
}

func (s *v1Subscriber) accumulateToolOutput(toolCallID, output string) {
	if tc := s.findToolCall(toolCallID); tc != nil {
		tc.Output = &output
	}
}

func (s *v1Subscriber) accumulateTextDelta(partID, delta string) {
	if b := s.findBlock(partID); b != nil {
		if b.block.Type == model.BlockText {
			b.block.Text += delta
		}
		return
	}
	s.blocks = append(s.blocks, v1AccumulatedBlock{partID: partID, block: model.TextBlock(delta)})
}

func (s *v1Subscriber) accumulateThinkingDelta(partID, delta string) {
	if b := s.findBlock(partID); b != nil {
		if b.block.Type == model.BlockThinking {
			b.block.Thinking += delta
		}
		return
	}
	s.blocks = append(s.blocks, v1AccumulatedBlock{partID: partID, block: model.ThinkingBlock(delta)})
}

// takeAccumulated copies the SSE-built blocks and tool calls.
func (s *v1Subscriber) takeAccumulated() ([]model.ContentBlock, []model.ToolCall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	blocks := make([]model.ContentBlock, 0, len(s.blocks))
	for _, b := range s.blocks {
		blocks = append(blocks, b.block)
	}
	return blocks, append([]model.ToolCall(nil), s.toolCalls...)
}

func (s *v1Subscriber) emitChunk(content string) {
	s.em.chunk(s.runID, content)
	s.streamedAny.Store(true)
}

func (s *v1Subscriber) emitThinking(content string) {
	s.em.thinking(content)
	s.streamedAny.Store(true)
}

func (s *v1Subscriber) emitToolUse(id, name string, input model.Value) {
	s.em.toolUse(id, name, input, "")
	s.streamedAny.Store(true)
}

func (s *v1Subscriber) emitToolResult(id, output string) {
	s.em.toolResult(id, output)
	s.streamedAny.Store(true)
}

func v1ValueIsNonEmptyObject(v model.Value) bool {
	return len(v) > 2 && v[0] == '{'
}

// v1SubscriberEntry is a subscriber and the working dir its listener uses.
type v1SubscriberEntry struct {
	workingDir string
	sub        *v1Subscriber
}

// v1ListenerState is the listener of one working directory. Guarded by
// v1sse.mu except connected.
type v1ListenerState struct {
	connected     atomic.Bool
	running       bool
	disabledUntil time.Time
}

// v1sse is the process-wide coordinator. One mutex guards the maps.
var v1sse = struct {
	mu          sync.Mutex
	subscribers map[string]v1SubscriberEntry
	listeners   map[string]*v1ListenerState
	// parents maps descendant (subagent) OpenCode sessions to an ancestor, so
	// a child's error fails the owning Jean run.
	parents map[string]string
	// dirs is the working directory seen for each OpenCode session, so a
	// child abort targets the child's own directory.
	dirs map[string]string
	// wg tracks listener goroutines so tests can wait for them.
	wg sync.WaitGroup
}{
	subscribers: map[string]v1SubscriberEntry{},
	listeners:   map[string]*v1ListenerState{},
	parents:     map[string]string{},
	dirs:        map[string]string{},
}

// v1Subscribe registers sub for an OpenCode session and returns the
// unsubscribe function.
func v1Subscribe(opencodeSessionID, workingDir string, sub *v1Subscriber) (unsubscribe func()) {
	v1sse.mu.Lock()
	if _, exists := v1sse.subscribers[opencodeSessionID]; exists {
		log.Printf("OpenCode shared SSE: replaced existing subscriber for session %s", opencodeSessionID)
	}
	v1sse.subscribers[opencodeSessionID] = v1SubscriberEntry{workingDir: workingDir, sub: sub}
	log.Printf("OpenCode shared SSE: register done opencode_session=%s subscribers_after=%d", opencodeSessionID, len(v1sse.subscribers))
	v1sse.mu.Unlock()
	return func() { v1Unsubscribe(opencodeSessionID) }
}

// v1Unsubscribe drops the subscriber of a session and the full descendant
// closure of its lineage and directories.
func v1Unsubscribe(opencodeSessionID string) {
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	if _, ok := v1sse.subscribers[opencodeSessionID]; ok {
		delete(v1sse.subscribers, opencodeSessionID)
		log.Printf("OpenCode shared SSE: unsubscribed %s subscribers_after=%d", opencodeSessionID, len(v1sse.subscribers))
	}
	removed := v1PruneDescendants(v1sse.parents, opencodeSessionID)
	for id := range removed {
		delete(v1sse.dirs, id)
	}
}

// v1PruneDescendants removes rootID and every transitive descendant from
// the child→parent map and returns the removed ids (rootID included).
func v1PruneDescendants(parents map[string]string, rootID string) map[string]bool {
	remove := map[string]bool{}
	if rootID == "" {
		return remove
	}
	remove[rootID] = true
	for added := true; added; {
		added = false
		for child, parent := range parents {
			if remove[parent] && !remove[child] {
				remove[child] = true
				added = true
			}
		}
	}
	for child := range parents {
		if remove[child] {
			delete(parents, child)
		}
	}
	return remove
}

// v1ResolveSubscriber finds the subscriber of a session: the session's own,
// or the first registered ancestor. Caller holds v1sse.mu.
func v1ResolveSubscriber(subscribers map[string]v1SubscriberEntry, parents map[string]string, opencodeSessionID string) (rootID string, entry v1SubscriberEntry, ok bool) {
	if opencodeSessionID == "" {
		return "", v1SubscriberEntry{}, false
	}
	if e, found := subscribers[opencodeSessionID]; found {
		return opencodeSessionID, e, true
	}
	seen := map[string]bool{opencodeSessionID: true}
	current := opencodeSessionID
	for {
		parent, found := parents[current]
		if !found || seen[parent] {
			return "", v1SubscriberEntry{}, false
		}
		seen[parent] = true
		if e, registered := subscribers[parent]; registered {
			return parent, e, true
		}
		current = parent
	}
}

func v1Resolve(opencodeSessionID string) (rootID string, entry v1SubscriberEntry, ok bool) {
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	return v1ResolveSubscriber(v1sse.subscribers, v1sse.parents, opencodeSessionID)
}

// v1LookupSubscriber is the session's own subscriber, nil when none.
func v1LookupSubscriber(opencodeSessionID string) *v1Subscriber {
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	if e, ok := v1sse.subscribers[opencodeSessionID]; ok {
		return e.sub
	}
	return nil
}

func v1RememberParent(sessionID, parentID string) {
	sessionID, parentID = strings.TrimSpace(sessionID), strings.TrimSpace(parentID)
	if sessionID == "" || parentID == "" || sessionID == parentID {
		return
	}
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	if v1sse.parents[sessionID] != parentID {
		log.Printf("OpenCode shared SSE: session lineage child=%s parent=%s", sessionID, parentID)
	}
	v1sse.parents[sessionID] = parentID
}

func v1RememberDirectory(sessionID, directory string) {
	sessionID, directory = strings.TrimSpace(sessionID), strings.TrimSpace(directory)
	if sessionID == "" || directory == "" {
		return
	}
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	if v1sse.dirs[sessionID] != directory {
		log.Printf("OpenCode shared SSE: session directory session=%s directory=%s", sessionID, directory)
	}
	v1sse.dirs[sessionID] = directory
}

func v1LookupDirectory(sessionID string) (string, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", false
	}
	v1sse.mu.Lock()
	defer v1sse.mu.Unlock()
	dir, ok := v1sse.dirs[sessionID]
	return dir, ok
}

// v1WaitTurnStarted blocks until the session's turn has streamed a part, or
// timeout.
func v1WaitTurnStarted(opencodeSessionID string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if sub := v1LookupSubscriber(opencodeSessionID); sub != nil && sub.turnStarted.Load() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// v1MarkSteered makes the session's running turn wait for session.idle
// before it ends.
func v1MarkSteered(opencodeSessionID string) {
	if sub := v1LookupSubscriber(opencodeSessionID); sub != nil {
		sub.steered.Store(true)
	}
}

// Session idle wait; variables so tests can shorten them.
var (
	// v1IdlePollInterval: how often the wait asks the server for the
	// session status, in case the session.idle event is lost.
	v1IdlePollInterval = 5 * time.Second
	// v1IdlePollFailLimit: give up when the server stays unreachable this
	// long (it stopped).
	v1IdlePollFailLimit = 30 * time.Second
)

// v1WaitForSessionIdle blocks until the session reaches a stable
// session.idle: every steered prompt finished and none restarted streaming.
// It has no time limit (#1017): it ends on a cancel, on idle (from the event
// or the server's session status), or when the server stays unreachable.
// true when the session reached idle.
func v1WaitForSessionIdle(sub *v1Subscriber, baseURL, workingDir, opencodeSessionID string) bool {
	const grace = 500 * time.Millisecond
	log.Printf("OpenCode: waiting for session.idle opencode_session=%s", opencodeSessionID)
	lastPoll := time.Now()
	var failingSince time.Time
	for {
		if sub.cancelled() {
			return false
		}
		if sub.sessionIdle.Load() {
			// A steered prompt mid-injection clears the flag on its first
			// streamed part, so re-check after a short grace.
			time.Sleep(grace)
			if sub.sessionIdle.Load() {
				log.Printf("OpenCode: reached stable session.idle opencode_session=%s", opencodeSessionID)
				return true
			}
			continue
		}
		if time.Since(lastPoll) >= v1IdlePollInterval {
			lastPoll = time.Now()
			idle, err := v1SessionIsIdle(baseURL, workingDir, opencodeSessionID)
			switch {
			case err != nil:
				if failingSince.IsZero() {
					failingSince = time.Now()
				}
				if time.Since(failingSince) > v1IdlePollFailLimit {
					log.Printf("OpenCode: idle-wait gave up, server unreachable opencode_session=%s: %v", opencodeSessionID, err)
					return false
				}
			case idle:
				// Let trailing streamed parts arrive first.
				time.Sleep(grace)
				log.Printf("OpenCode: idle per session status opencode_session=%s", opencodeSessionID)
				return true
			default:
				failingSince = time.Time{}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// v1SessionIsIdle asks GET /session/status, a map of the busy sessions: a
// session missing from it is idle (https://opencode.ai/docs/server).
func v1SessionIsIdle(baseURL, workingDir, opencodeSessionID string) (bool, error) {
	resp, err := v1Send(context.Background(), 5*time.Second, http.MethodGet,
		v1Query(v1URL(baseURL, "session", "status"), workingDir, true), nil)
	if err != nil {
		return false, err
	}
	if !resp.ok() {
		return false, fmt.Errorf("session status: %s", resp.statusText())
	}
	statuses, err := resp.decode()
	if err != nil {
		return false, err
	}
	status, ok := jsonGet(statuses, opencodeSessionID)
	if !ok || status == nil {
		return true, nil
	}
	return jsonStrOr(status, "type", "") == "idle", nil
}

// v1UnseenSuffix is the part of fullText after emittedLen bytes, "" when
// nothing is new or emittedLen splits a character.
func v1UnseenSuffix(fullText string, emittedLen int) string {
	if emittedLen >= len(fullText) {
		return ""
	}
	if emittedLen < 0 || !utf8.RuneStart(fullText[emittedLen]) {
		return ""
	}
	return fullText[emittedLen:]
}

// v1ProcessMessagePart handles a message.part.updated part for its own
// session's subscriber.
func v1ProcessMessagePart(part any, sub *v1Subscriber, workingDir string) bool {
	// The marker of a started compaction is a part of a user message. A later
	// update of the same part is not a new start.
	if partID := jsonStrOr(part, "id", ""); jsonStrOr(part, "type", "") == "compaction" && !sub.cancelled() {
		if _, seen := sub.tracked[partID]; seen {
			return false
		}
		sub.tracked[partID] = &v1TrackedPart{sessionID: jsonStrOr(part, "sessionID", ""), kind: v1PartOther}
		sub.noteStreamingActivity()
		sub.em.events.Compacting(true)
		return true
	}
	if sub.cancelled() || sub.userMessages[jsonStrOr(part, "messageID", "")] {
		return false
	}
	sub.noteStreamingActivity()

	partType := jsonStrOr(part, "type", "")
	partID := jsonStrOr(part, "id", "")
	partSessionID := jsonStrOr(part, "sessionID", "")

	switch partType {
	case "text":
		text := jsonStrOr(part, "text", "")
		sub.accumulateText(partID, text)
		var suffix string
		if t, ok := sub.tracked[partID]; ok && t.kind == v1PartText {
			suffix = v1UnseenSuffix(text, t.emittedLen)
			// Never move backwards: a stale snapshot must not make later
			// deltas re-emit seen text.
			if len(text) > t.emittedLen {
				t.emittedLen = len(text)
			}
		} else {
			sub.tracked[partID] = &v1TrackedPart{sessionID: partSessionID, kind: v1PartText, emittedLen: len(text)}
		}
		if suffix != "" {
			sub.emitChunk(suffix)
			return true
		}
		return false

	case "reasoning":
		text := jsonStrOr(part, "text", "")
		sub.accumulateThinking(partID, text)
		var suffix string
		t, ok := sub.tracked[partID]
		switch {
		case ok && t.kind == v1PartReasoning:
			suffix = v1UnseenSuffix(text, t.emittedLen)
			if len(text) > t.emittedLen {
				t.emittedLen = len(text)
			}
		case ok && t.kind == v1PartText:
			prev := t.emittedLen
			sub.tracked[partID] = &v1TrackedPart{sessionID: partSessionID, kind: v1PartReasoning, emittedLen: max(len(text), prev)}
			suffix = v1UnseenSuffix(text, prev)
		default:
			sub.tracked[partID] = &v1TrackedPart{sessionID: partSessionID, kind: v1PartReasoning, emittedLen: len(text)}
		}
		if suffix != "" {
			sub.emitThinking(suffix)
			return true
		}
		return false

	case "tool", "tool_call":
		return v1ProcessToolPart(part, sub, workingDir, partID, partSessionID)
	}

	if partID != "" {
		if _, ok := sub.tracked[partID]; !ok {
			sub.tracked[partID] = &v1TrackedPart{sessionID: partSessionID, kind: v1PartOther}
		}
	}
	return false
}

func v1ProcessToolPart(part any, sub *v1Subscriber, workingDir, partID, partSessionID string) bool {
	rawName, ok := jsonStr(part, "tool")
	if _, found := jsonGet(part, "tool"); !found {
		rawName, ok = jsonStr(part, "tool_name")
	}
	if !ok {
		rawName = "tool"
	}
	toolCallID := v1ToolCallID(part, true)
	state, _ := jsonGet(part, "state")
	input, found := jsonGet(state, "input")
	if !found {
		input, found = jsonGet(part, "tool_input")
	}
	if !found {
		input = map[string]any{}
	}

	// The SSE input of a question tool is often a placeholder (0). Fetch the
	// question so the frontend can render it.
	if rawName == "question" {
		if enriched, ok := v1FetchQuestionInput(workingDir, toolCallID); ok {
			input = enriched
		}
	}

	toolName, value := normalizedTool(rawName, input)
	sub.accumulateTool(partID, toolCallID, toolName, input, value)

	t, ok := sub.tracked[partID]
	var existingOutput *string
	if ok && t.kind == v1PartTool {
		existingOutput = t.lastOutput
	}
	if !ok {
		t = &v1TrackedPart{sessionID: partSessionID, kind: v1PartTool, toolCallID: toolCallID, toolName: toolName}
		sub.tracked[partID] = t
	}
	if t.sessionID != partSessionID {
		t.sessionID = partSessionID
	}
	if t.kind != v1PartTool {
		// Only tool entries update; a part tracked as another kind keeps
		// its kind and emits nothing.
		return false
	}

	emitted := false
	var emitUse bool
	var resultOutput *string
	t.toolCallID = toolCallID
	t.toolName = toolName
	hasInput := isNonEmptyObject(input)
	if !t.emittedStarted {
		emitUse = true
		t.emittedStarted = true
		t.emittedInput = hasInput
		emitted = true
	} else if !t.emittedInput && hasInput {
		// Re-emit with the input the first tool_use lacked.
		emitUse = true
		t.emittedInput = true
		emitted = true
	}

	if output, ok := v1ToolStateOutput(state); ok {
		if existingOutput == nil || *existingOutput != output {
			t.lastOutput = &output
			resultOutput = &output
			emitted = true
		}
	}

	if resultOutput != nil {
		sub.accumulateToolOutput(toolCallID, *resultOutput)
	}
	if emitUse {
		sub.emitToolUse(toolCallID, toolName, value)
	}
	if resultOutput != nil {
		sub.emitToolResult(toolCallID, *resultOutput)
	}
	return emitted
}

// v1ToolCallID is the call id of a tool part: callID (or tool_call_id on
// the SSE path), then the part id, then "tool-call".
func v1ToolCallID(part any, sse bool) string {
	field, found := jsonGet(part, "callID")
	if !found && sse {
		field, found = jsonGet(part, "tool_call_id")
	}
	if s, ok := field.(string); found && ok {
		return s
	}
	return jsonStrOr(part, "id", "tool-call")
}

// v1ToolStateOutput is the output a completed tool reports, or the error of
// a failed one.
func v1ToolStateOutput(state any) (string, bool) {
	switch jsonStrOr(state, "status", "") {
	case "completed":
		return jsonStr(state, "output")
	case "error":
		return jsonStr(state, "error")
	}
	return "", false
}

// v1ProcessPartDelta handles message.part.delta.
func v1ProcessPartDelta(properties any, sub *v1Subscriber) bool {
	if sub.cancelled() || sub.userMessages[jsonStrOr(properties, "messageID", "")] {
		return false
	}
	sub.noteStreamingActivity()

	deltaSessionID := jsonStrOr(properties, "sessionID", "")
	partID := jsonStrOr(properties, "partID", "")
	field := jsonStrOr(properties, "field", "")
	delta := jsonStrOr(properties, "delta", "")
	if partID == "" || delta == "" {
		return false
	}

	t, ok := sub.tracked[partID]
	switch {
	case ok && t.kind == v1PartText && field == "text":
		t.emittedLen += len(delta)
		sub.accumulateTextDelta(partID, delta)
		sub.emitChunk(delta)
		return true
	case ok && t.kind == v1PartReasoning && field == "text":
		t.emittedLen += len(delta)
		sub.accumulateThinkingDelta(partID, delta)
		sub.emitThinking(delta)
		return true
	case ok && t.kind == v1PartTool && strings.Contains(field, "output"):
		next := delta
		if t.lastOutput != nil {
			next = *t.lastOutput + delta
		}
		t.lastOutput = &next
		sub.accumulateToolOutput(t.toolCallID, next)
		sub.emitToolResult(t.toolCallID, next)
		return true
	case field == "text":
		sub.tracked[partID] = &v1TrackedPart{sessionID: deltaSessionID, kind: v1PartText, emittedLen: len(delta)}
		sub.accumulateTextDelta(partID, delta)
		sub.emitChunk(delta)
		return true
	}
	return false
}

// v1ProcessEvent handles one SSE data payload and reports whether it
// produced client-visible output. Unparsable data is false.
func v1ProcessEvent(data string) bool {
	event, err := parseJSON([]byte(data))
	if err != nil {
		log.Printf("OpenCode shared SSE: JSON parse error: %v, raw: %s", err, data)
		return false
	}

	// The wire format nests the event under `payload` and may carry the
	// emitting instance's `directory`.
	eventDirectory, hasEventDirectory := "", false
	if dir, ok := jsonStr(event, "directory"); ok {
		eventDirectory, hasEventDirectory = trimmedNonEmpty(dir)
	}
	envelope := event
	if payload, found := jsonGet(event, "payload"); found {
		envelope = payload
	}
	eventType, ok := jsonStr(envelope, "type")
	if !ok {
		return false
	}
	properties, _ := jsonGet(envelope, "properties")

	switch eventType {
	case "server.connected", "server.heartbeat":
		return false

	case "session.created", "session.updated":
		// Track lineage so child errors reach the primary subscriber.
		info, found := jsonGet(properties, "info")
		if !found {
			info = properties
		}
		sessionID, ok := jsonStr(info, "id")
		if !ok {
			sessionID = jsonStrOr(properties, "sessionID", "")
		}
		if parentID, ok := jsonStr(info, "parentID"); ok {
			v1RememberParent(sessionID, parentID)
		}
		dir, hasDir := "", false
		if d, ok := jsonStr(info, "directory"); ok {
			dir, hasDir = trimmedNonEmpty(d)
		}
		if !hasDir {
			dir, hasDir = eventDirectory, hasEventDirectory
		}
		if hasDir {
			v1RememberDirectory(sessionID, dir)
		}
		return false

	case "message.part.updated", "message.part", "message.part.added":
		// Only the primary session streams; child parts stay isolated.
		part, found := jsonGet(properties, "part")
		if !found {
			part = properties
		}
		v1sse.mu.Lock()
		entry, ok := v1sse.subscribers[jsonStrOr(part, "sessionID", "")]
		v1sse.mu.Unlock()
		if !ok {
			return false
		}
		entry.sub.mu.Lock()
		defer entry.sub.mu.Unlock()
		return v1ProcessMessagePart(part, entry.sub, entry.workingDir)

	case "message.part.delta":
		sub := v1LookupSubscriber(jsonStrOr(properties, "sessionID", ""))
		if sub == nil {
			return false
		}
		sub.mu.Lock()
		defer sub.mu.Unlock()
		return v1ProcessPartDelta(properties, sub)

	case "message.created":
		return false

	case "message.updated":
		// A failing local/custom provider sets info.error; the blocking
		// /message POST often does not return for it.
		info, found := jsonGet(properties, "info")
		if !found {
			info = properties
		}
		role := jsonStrOr(info, "role", "")
		sessionID, ok := jsonStr(info, "sessionID")
		if !ok {
			sessionID = jsonStrOr(properties, "sessionID", "")
		}
		// OpenCode sends a user message before its parts, so its id is
		// known when the prompt's text part arrives.
		if role == "user" {
			if id := jsonStrOr(info, "id", ""); id != "" {
				if sub := v1LookupSubscriber(sessionID); sub != nil {
					sub.mu.Lock()
					sub.userMessages[id] = true
					sub.mu.Unlock()
				}
			}
			return false
		}
		errValue, found := jsonGet(info, "error")
		if !found {
			return false
		}
		if role != "assistant" && role != "" {
			return false
		}
		if sessionID == "" {
			return false
		}
		if hasEventDirectory {
			v1RememberDirectory(sessionID, eventDirectory)
		}
		return v1SurfaceError(sessionID, errValue)

	case "session.error":
		sessionID := jsonStrOr(properties, "sessionID", "")
		errValue, found := jsonGet(properties, "error")
		if !found || sessionID == "" {
			return false
		}
		if hasEventDirectory {
			v1RememberDirectory(sessionID, eventDirectory)
		}
		return v1SurfaceError(sessionID, errValue)

	case "session.compacted":
		sub := v1LookupSubscriber(jsonStrOr(properties, "sessionID", ""))
		if sub == nil {
			return false
		}
		sub.em.events.Compacting(false)
		return true

	case "session.idle":
		// The session's queue (turn and steered prompts) drained. Only the
		// primary session counts; a child going idle does not.
		sessionID, ok := jsonStr(properties, "sessionID")
		if !ok {
			info, _ := jsonGet(properties, "info")
			sessionID = jsonStrOr(info, "id", "")
		}
		if sub := v1LookupSubscriber(sessionID); sub != nil {
			sub.sessionIdle.Store(true)
			log.Printf("OpenCode shared SSE: session.idle opencode_session=%s", sessionID)
		}
		return false

	case "session.status":
		// OpenCode retries rate-limited provider calls itself and reports
		// each wait as status {type: retry, attempt, message, next (epoch
		// ms)}. Child retries stall the parent, so they fan in.
		status, _ := jsonGet(properties, "status")
		if t, _ := jsonStr(status, "type"); t != "retry" {
			return false
		}
		sessionID := jsonStrOr(properties, "sessionID", "")
		_, entry, ok := v1Resolve(sessionID)
		if !ok {
			return false
		}
		next, _ := jsonU64(status, "next")
		now := uint64(time.Now().UnixMilli())
		var delay uint64
		if next > now {
			delay = next - now
		}
		attempt, _ := jsonU64(status, "attempt")
		log.Printf("OpenCode shared SSE: retry attempt=%d delay_ms=%d opencode_session=%s", attempt, delay, sessionID)
		entry.sub.em.backendRetry(attempt, delay, jsonStrOr(status, "message", ""))
		return true

	case "permission.asked", "permission.v2.asked":
		// Without an answer the /message POST blocks forever (issue #625).
		eventDir := ""
		if hasEventDirectory {
			eventDir = eventDirectory
		}
		v1HandlePermissionAsked(eventType, properties, eventDir, hasEventDirectory)
		return true

	case "permission.replied", "permission.v2.replied":
		v1HandlePermissionReplied(properties)
		return false
	}
	return false
}

// v1SurfaceError records an upstream error seen on SSE for the session's
// owning run, emits chat:error once, unblocks the /message POST without
// marking a user cancel, and aborts the session server-side.
func v1SurfaceError(opencodeSessionID string, errValue any) bool {
	msg, ok := v1FormatErrorObject(errValue)
	if !ok {
		return false
	}
	rootID, entry, ok := v1Resolve(opencodeSessionID)
	if !ok {
		log.Printf("OpenCode shared SSE: upstream error for unknown session=%s (no parent subscriber)", opencodeSessionID)
		return false
	}
	// Emit chat:error before the force abort unblocks the turn, so the
	// error event always comes before the turn ends.
	if entry.sub.recordUpstreamError(msg) {
		entry.sub.setForceAbort()
		return true
	}
	log.Printf("OpenCode shared SSE: upstream error event_session=%s root_session=%s msg=%s", opencodeSessionID, rootID, msg)
	entry.sub.em.error(msg)
	entry.sub.setForceAbort()
	// Abort the errored session (maybe a child, with its own directory) and
	// the root so the parent turn stops waiting.
	if rootID != opencodeSessionID {
		childDir, _ := v1LookupDirectory(opencodeSessionID)
		registry.AbortOpenCodeSession(opencodeSessionID, childDir)
	}
	registry.AbortOpenCodeSession(rootID, entry.workingDir)
	return true
}

// v1ParsePermissionRequest builds a request from permission.asked or
// permission.v2.asked properties.
func v1ParsePermissionRequest(eventType string, properties any, workingDir *string) (model.OpenCodePermissionRequest, bool) {
	requestID, ok := jsonStr(properties, "id")
	sessionID := jsonStrOr(properties, "sessionID", "")
	if !ok || requestID == "" || sessionID == "" {
		return model.OpenCodePermissionRequest{}, false
	}
	isV2 := strings.Contains(eventType, "v2")
	permissionKey, patternsKey, alwaysKey, apiVersion := "permission", "patterns", "always", "v1"
	if isV2 {
		permissionKey, patternsKey, alwaysKey, apiVersion = "action", "resources", "save", "v2"
	}
	patterns, ok := jsonStrings(properties, patternsKey)
	if !ok {
		patterns = []string{}
	}
	always, ok := jsonStrings(properties, alwaysKey)
	if !ok {
		always = append([]string{}, patterns...)
	}
	var toolCallID *string
	tool, _ := jsonGet(properties, "tool")
	if id, ok := jsonStr(tool, "callID"); ok {
		toolCallID = &id
	} else {
		source, _ := jsonGet(properties, "source")
		if id, ok := jsonStr(source, "callID"); ok {
			toolCallID = &id
		}
	}
	var metadata model.Value
	if m, found := jsonGet(properties, "metadata"); found && m != nil {
		metadata = toValue(m)
	}
	return model.OpenCodePermissionRequest{
		RequestID:         requestID,
		OpencodeSessionID: sessionID,
		Permission:        jsonStrOr(properties, permissionKey, "unknown"),
		Patterns:          patterns,
		Always:            always,
		Metadata:          metadata,
		ToolCallID:        toolCallID,
		WorkingDir:        workingDir,
		APIVersion:        apiVersion,
	}, true
}

// v1HandlePermissionAsked answers the ask itself in yolo mode, else asks the
// user.
func v1HandlePermissionAsked(eventType string, properties any, eventDir string, hasEventDir bool) {
	sessionID := jsonStrOr(properties, "sessionID", "")
	if sessionID == "" {
		log.Printf("OpenCode permission.asked missing sessionID")
		return
	}
	if hasEventDir {
		v1RememberDirectory(sessionID, eventDir)
	}
	_, entry, ok := v1Resolve(sessionID)
	if !ok {
		log.Printf("OpenCode permission.asked for unknown session=%s (no parent subscriber)", sessionID)
		return
	}
	// Prefer the event's (child's) directory so the reply reaches the right
	// instance.
	workingDir := entry.workingDir
	if hasEventDir {
		workingDir = eventDir
	} else if dir, ok := v1LookupDirectory(sessionID); ok {
		workingDir = dir
	}
	sub := entry.sub

	request, ok := v1ParsePermissionRequest(eventType, properties, &workingDir)
	if !ok {
		log.Printf("OpenCode permission.asked could not be parsed: %v", properties)
		return
	}
	log.Printf("OpenCode permission.asked jean_session=%s request_id=%s permission=%s patterns=%v api=%s",
		sub.em.sessionID, request.RequestID, request.Permission, request.Patterns, request.APIVersion)

	// Yolo: approve "always" so later matching asks do not block again.
	if shouldAutoApprove(sub.em.sessionID, sub.executionMode) {
		log.Printf("OpenCode: auto-approving permission in yolo mode request_id=%s", request.RequestID)
		if err := v1AutoApprove(sub.em.rt, workingDir, request); err != nil {
			// Fall through to the UI so the user can still unblock.
			log.Printf("OpenCode: failed to auto-approve permission request_id=%s: %v", request.RequestID, err)
		} else {
			return
		}
	}
	sub.em.permissionRequest(request)
}

// v1AutoApprove replies "always" to the permission request on the shared
// server.
func v1AutoApprove(rt *core.Runtime, workingDir string, request model.OpenCodePermissionRequest) error {
	server, err := acquireServer(rt)
	if err != nil {
		return err
	}
	defer releaseServer(rt)
	if server.API != v1API {
		return errV1ServerChanged
	}
	return replyPermissionV1(server, workingDir, request.RequestID, "always", "", request.OpencodeSessionID, request.APIVersion)
}

// v1HandlePermissionReplied tells clients a request was answered (by
// auto-approve or another client).
func v1HandlePermissionReplied(properties any) {
	sessionID := jsonStrOr(properties, "sessionID", "")
	requestID := jsonStrOr(properties, "requestID", "")
	if sessionID == "" || requestID == "" {
		return
	}
	_, entry, ok := v1Resolve(sessionID)
	if !ok {
		return
	}
	entry.sub.em.permissionReplied(requestID, jsonStrOr(properties, "reply", ""))
}
