package opencode

import (
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Folds OpenCode 2.x /api/event events into one Jean turn. Pure: no I/O.
// The executor feeds every event of the server through apply and acts on
// the returned emits.

type v2EmitKind int

const (
	v2EmitChunk v2EmitKind = iota
	v2EmitThinking
	v2EmitToolUse
	v2EmitToolResult
	v2EmitRetry
	v2EmitPermissionAsked
	v2EmitPermissionReplied
	v2EmitFormCreated
)

// v2Emit is what a turn event asks the executor to do. Only the fields of
// its kind are set.
type v2Emit struct {
	kind v2EmitKind
	// text is the Chunk and Thinking delta.
	text string
	// id, name, input: ToolUse; id, output: ToolResult.
	id     string
	name   string
	input  model.Value
	output string
	// Retry
	attempt uint64
	atMs    uint64
	reason  string
	// PermissionAsked
	request model.OpenCodePermissionRequest
	// PermissionReplied
	requestID string
	reply     string
	// FormCreated; question marks a question tool form, answered through
	// Jean's question UI.
	sessionID string
	formID    string
	question  bool
}

type v2OutcomeKind int

const (
	v2Succeeded v2OutcomeKind = iota + 1
	v2Failed
	v2Interrupted
)

// v2Outcome is how an execution ended; the zero value is no outcome yet.
type v2Outcome struct {
	kind  v2OutcomeKind
	error string // v2Failed
}

func (o v2Outcome) known() bool { return o.kind != 0 }

type v2PartKind int

const (
	v2PartText v2PartKind = iota
	v2PartReasoning
)

type v2PartKey struct {
	messageID string
	ordinal   uint64
	kind      v2PartKind
}

type v2TurnState struct {
	root string
	// lineage is the root session plus every subagent session created
	// under it.
	lineage map[string]bool
	// sent are the inbox ids of every message this turn sent (prompt and
	// steers); undelivered those the server has not delivered yet.
	sent        []string
	undelivered map[string]bool
	blocks      []model.ContentBlock
	openParts   map[v2PartKey]int
	toolNames   map[string]string
	toolCalls   []model.ToolCall
	usage       *model.UsageData
	outcome     v2Outcome
	// agents maps the child session of each running background subagent to
	// the tool calls that started it. The session goes idle while they
	// work; the report of each one starts a new execution.
	agents map[string][]string
	// reports are the subagent reports queued in the inbox, by inbox id.
	reports map[string]v2AgentReport
}

// v2AgentReport is the message a background subagent sends to its parent
// when it stops.
type v2AgentReport struct {
	child  string
	text   string
	failed bool
}

// v2ParseAgentReport reads a synthetic message: an inbox payload or a
// history item. ok is false when it is not a subagent report.
func v2ParseAgentReport(message any) (report v2AgentReport, ok bool) {
	metadata := jsonPath(message, "metadata")
	child := str(metadata, "childID")
	if str(metadata, "source") != "subagent" || child == "" {
		return v2AgentReport{}, false
	}
	text := strings.TrimSpace(str(message, "text"))
	// <subagent sessionID="..." state="..." description="...">\n...\n</subagent>
	if body, wrapped := strings.CutSuffix(text, "\n</subagent>"); wrapped && strings.HasPrefix(body, "<subagent ") {
		if _, inner, found := strings.Cut(body, ">\n"); found {
			text = strings.TrimSpace(inner)
		}
	}
	return v2AgentReport{child: child, text: text, failed: str(metadata, "state") != "completed"}, true
}

// v2TurnResult is the reply of a turn.
type v2TurnResult struct {
	content       string
	contentBlocks []model.ContentBlock
	toolCalls     []model.ToolCall
	usage         *model.UsageData
}

func newV2TurnState(rootSessionID string) *v2TurnState {
	return &v2TurnState{
		root:        rootSessionID,
		lineage:     map[string]bool{rootSessionID: true},
		undelivered: map[string]bool{},
		openParts:   map[v2PartKey]int{},
		toolNames:   map[string]string{},
		agents:      map[string][]string{},
		reports:     map[string]v2AgentReport{},
	}
}

func str(v any, key string) string {
	s, _ := jsonStr(v, key)
	return s
}

// v2ErrorMessage is data.error.message, or a generic failure.
func v2ErrorMessage(data any) string {
	if message := str(jsonPath(data, "error"), "message"); message != "" {
		return message
	}
	return "OpenCode run failed"
}

// v2ToolOutputText joins the text items of data.content.
func v2ToolOutputText(data any) string {
	content, _ := jsonGet(data, "content")
	items, ok := content.([]any)
	if !ok {
		return ""
	}
	var texts []string
	for _, item := range items {
		if text, ok := jsonStr(item, "text"); ok {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "\n")
}

// v2UsageFromTokens is the usage of one step or history message (owner):
// its tokens object plus its cost.
func v2UsageFromTokens(tokens, owner any) *model.UsageData {
	number := func(v any, key string) uint64 { n, _ := jsonU64(v, key); return n }
	cache, _ := jsonGet(tokens, "cache")
	usage := &model.UsageData{
		InputTokens:              number(tokens, "input"),
		OutputTokens:             number(tokens, "output"),
		CacheReadInputTokens:     number(cache, "read"),
		CacheCreationInputTokens: number(cache, "write"),
	}
	if cost, ok := jsonF64(owner, "cost"); ok {
		c := model.F64(cost)
		usage.CostUSD = &c
	}
	return usage
}

// expectDelivery tracks a message this turn sent (the prompt or a steer).
// The turn cannot end before the server delivers every tracked message, so
// a late end event of an earlier execution does not end it, and a steer
// sent near the end is part of the turn.
func (s *v2TurnState) expectDelivery(inboxID string) {
	s.undelivered[inboxID] = true
	s.sent = append(s.sent, inboxID)
}

// currentOutcome is the turn's end, unknown until every sent message was
// delivered and every background subagent reported.
func (s *v2TurnState) currentOutcome() v2Outcome {
	if len(s.sent) == 0 || len(s.undelivered) > 0 {
		return v2Outcome{}
	}
	if s.outcome.kind == v2Succeeded && len(s.agents) > 0 {
		return v2Outcome{}
	}
	return s.outcome
}

func (s *v2TurnState) isSent(id string) bool {
	for _, sent := range s.sent {
		if sent == id {
			return true
		}
	}
	return false
}

// agentStarted tracks a tool call that left a subagent in the background.
func (s *v2TurnState) agentStarted(child, callID string) {
	s.agents[child] = append(s.agents[child], callID)
}

// agentReported makes the report the output of the tool calls that started
// the subagent.
func (s *v2TurnState) agentReported(report v2AgentReport) []v2Emit {
	var emits []v2Emit
	for _, id := range s.agents[report.child] {
		if call := s.findToolCall(id); call != nil {
			call.Output = &report.text
			if report.failed {
				isError := true
				call.IsError = &isError
			}
			emits = append(emits, v2Emit{kind: v2EmitToolResult, id: id, output: report.text})
		}
	}
	delete(s.agents, report.child)
	return emits
}

// resyncAgents catches up on background subagents from the children that
// still run and the session history (newest first).
func (s *v2TurnState) resyncAgents(running []string, messages []any) []v2Emit {
	still := map[string]bool{}
	for _, child := range running {
		still[child] = true
		if _, known := s.agents[child]; !known {
			s.agents[child] = nil
		}
	}
	var emits []v2Emit
	for _, message := range messages {
		if report, ok := v2ParseAgentReport(message); ok && !still[report.child] {
			emits = append(emits, s.agentReported(report)...)
		}
	}
	for child := range s.agents {
		if !still[child] {
			delete(s.agents, child)
		}
	}
	return emits
}

// resync catches up from GET /api/session/{id}/message (newest first) after
// the event stream reconnects, in case delivery or end events fell in the
// gap.
func (s *v2TurnState) resync(messages []any) {
	newestOurs := -1
	for i, message := range messages {
		if id := str(message, "id"); s.isSent(id) {
			delete(s.undelivered, id)
			if newestOurs < 0 {
				newestOurs = i
			}
		}
	}
	if newestOurs < 0 {
		return
	}
	latest := messages[0]
	if str(latest, "type") != "idle" {
		// A subagent report can have started a new execution in the gap.
		s.outcome = v2Outcome{}
		return
	}
	if len(s.undelivered) > 0 || newestOurs == 0 {
		return
	}
	switch str(latest, "outcome") {
	case "succeeded":
		s.outcome = v2Outcome{kind: v2Succeeded}
	case "interrupted":
		s.outcome = v2Outcome{kind: v2Interrupted}
	case "failed":
		message := ""
		if len(messages) > 1 {
			message = v2ErrorMessage(messages[1])
		}
		s.outcome = v2Outcome{kind: v2Failed, error: message}
	}
}

func (s *v2TurnState) apply(event any) []v2Emit {
	kind := str(event, "type")
	data, _ := jsonGet(event, "data")
	session := str(data, "sessionID")
	isRoot := session == s.root
	inLineage := s.lineage[session]

	switch {
	case kind == "session.created":
		if parent := str(data, "parentID"); session != "" && s.lineage[parent] {
			s.lineage[session] = true
		}
	case kind == "session.inbox.enqueued" && isRoot:
		if report, ok := v2ParseAgentReport(jsonPath(data, "item", "payload")); ok {
			s.reports[str(data, "inboxID")] = report
		}
	case kind == "session.inbox.delivered" && isRoot:
		id := str(data, "inboxID")
		if s.undelivered[id] {
			delete(s.undelivered, id)
			// An end event seen so far belongs to an earlier execution.
			s.outcome = v2Outcome{}
		}
		if report, ok := s.reports[id]; ok {
			delete(s.reports, id)
			// The parent now works on the report.
			s.outcome = v2Outcome{}
			return s.agentReported(report)
		}
	case kind == "session.execution.started" && isRoot:
		s.outcome = v2Outcome{}
	case kind == "session.execution.succeeded" && isRoot:
		s.outcome = v2Outcome{kind: v2Succeeded}
	case kind == "session.execution.failed" && isRoot:
		s.outcome = v2Outcome{kind: v2Failed, error: v2ErrorMessage(data)}
	case kind == "session.execution.interrupted" && isRoot:
		s.outcome = v2Outcome{kind: v2Interrupted}
	case (kind == "session.text.started" || kind == "session.reasoning.started") && isRoot:
		s.openPart(data, v2PartKindOf(kind))
	case (kind == "session.text.delta" || kind == "session.reasoning.delta") && isRoot:
		delta := str(data, "delta")
		s.appendText(s.openPart(data, v2PartKindOf(kind)), delta)
		return v2PartEmit(v2PartKindOf(kind), delta)
	case (kind == "session.text.ended" || kind == "session.reasoning.ended") && isRoot:
		full := str(data, "text")
		index := s.openPart(data, v2PartKindOf(kind))
		missing, ok := strings.CutPrefix(full, v2BlockText(s.blocks[index]))
		if !ok {
			// A delta was lost (stream gap): keep the server's full text.
			s.setText(index, full)
			return nil
		}
		s.appendText(index, missing)
		return v2PartEmit(v2PartKindOf(kind), missing)
	case kind == "session.tool.input.started" && isRoot:
		s.toolNames[str(data, "id")] = str(data, "name")
	case kind == "session.tool.called" && isRoot:
		return s.toolCalled(data)
	case (kind == "session.tool.success" || kind == "session.tool.failed") && isRoot:
		failed := kind == "session.tool.failed"
		output := v2ToolOutputText(data)
		if failed && output == "" {
			output = v2ErrorMessage(data)
		}
		id := str(data, "id")
		call := s.findToolCall(id)
		if call == nil {
			return nil
		}
		if child := v2BackgroundAgent(call.Name, data); child != "" {
			// The output only says that the subagent started; its report
			// replaces it.
			s.agentStarted(child, id)
			return nil
		}
		call.Output = &output
		call.IsError = nil
		if failed {
			isError := true
			call.IsError = &isError
		}
		return []v2Emit{{kind: v2EmitToolResult, id: id, output: output}}
	case kind == "session.step.ended" && isRoot:
		if tokens, ok := jsonGet(data, "tokens"); ok {
			s.usage = v2UsageFromTokens(tokens, data)
		}
	case kind == "session.retry.scheduled" && inLineage:
		attempt, _ := jsonU64(data, "attempt")
		at, _ := jsonU64(data, "at")
		return []v2Emit{{kind: v2EmitRetry, attempt: attempt, atMs: at, reason: v2ErrorMessage(data)}}
	case kind == "permission.asked" && inLineage:
		var workingDir *string
		if location, ok := jsonGet(event, "location"); ok {
			if dir := str(location, "directory"); dir != "" {
				workingDir = &dir
			}
		}
		return []v2Emit{{kind: v2EmitPermissionAsked, request: v2PermissionRequest(data, workingDir)}}
	case kind == "permission.replied" && inLineage:
		return []v2Emit{{kind: v2EmitPermissionReplied, requestID: str(data, "requestID"), reply: str(data, "reply")}}
	case kind == "form.created":
		form, _ := jsonGet(data, "form")
		formSession := str(form, "sessionID")
		if s.lineage[formSession] {
			metadata, hasMetadata := jsonGet(form, "metadata")
			return []v2Emit{{
				kind:      v2EmitFormCreated,
				sessionID: formSession,
				formID:    str(form, "id"),
				question:  hasMetadata && str(metadata, "kind") == "question",
			}}
		}
	}
	return nil
}

func (s *v2TurnState) openPart(data any, kind v2PartKind) int {
	ordinal, _ := jsonU64(data, "ordinal")
	key := v2PartKey{messageID: str(data, "assistantMessageID"), ordinal: ordinal, kind: kind}
	if index, ok := s.openParts[key]; ok {
		return index
	}
	if kind == v2PartText {
		s.blocks = append(s.blocks, model.TextBlock(""))
	} else {
		s.blocks = append(s.blocks, model.ThinkingBlock(""))
	}
	s.openParts[key] = len(s.blocks) - 1
	return len(s.blocks) - 1
}

func (s *v2TurnState) appendText(index int, delta string) {
	switch b := &s.blocks[index]; b.Type {
	case model.BlockText:
		b.Text += delta
	case model.BlockThinking:
		b.Thinking += delta
	}
}

func (s *v2TurnState) setText(index int, full string) {
	switch b := &s.blocks[index]; b.Type {
	case model.BlockText:
		b.Text = full
	case model.BlockThinking:
		b.Thinking = full
	}
}

func v2PartEmit(kind v2PartKind, delta string) []v2Emit {
	if delta == "" {
		return nil
	}
	if kind == v2PartText {
		return []v2Emit{{kind: v2EmitChunk, text: delta}}
	}
	return []v2Emit{{kind: v2EmitThinking, text: delta}}
}

func (s *v2TurnState) findToolCall(id string) *model.ToolCall {
	for i := range s.toolCalls {
		if s.toolCalls[i].ID == id {
			return &s.toolCalls[i]
		}
	}
	return nil
}

func (s *v2TurnState) toolCalled(data any) []v2Emit {
	id := str(data, "id")
	rawName := s.toolNames[id]
	if rawName == "" {
		rawName = "tool"
	}
	input, ok := jsonGet(data, "input")
	if !ok {
		input = map[string]any{}
	}
	name, value := normalizedTool(rawName, input)
	if call := s.findToolCall(id); call != nil {
		call.Input = value
	} else {
		s.toolCalls = append(s.toolCalls, model.ToolCall{ID: id, Name: name, Input: value})
		s.blocks = append(s.blocks, model.ToolUseBlock(id))
	}
	return []v2Emit{{kind: v2EmitToolUse, id: id, name: name, input: value}}
}

// v2BackgroundAgent is the child session a subagent call left running in the
// background, "" for any other tool result.
func v2BackgroundAgent(toolName string, result any) string {
	metadata := jsonPath(result, "metadata")
	if toolName != "Task" || str(metadata, "status") != "running" {
		return ""
	}
	return str(metadata, "sessionID")
}

// historyTool adds a tool item of a history assistant message.
func (s *v2TurnState) historyTool(item any) {
	id := str(item, "id")
	state, _ := jsonGet(item, "state")
	input, _ := jsonGet(state, "input")
	if _, isObject := input.(map[string]any); !isObject {
		input = map[string]any{}
	}
	name, value := normalizedTool(str(item, "name"), input)
	call := model.ToolCall{ID: id, Name: name, Input: value}
	switch str(state, "status") {
	case "completed":
		if child := v2BackgroundAgent(name, state); child != "" {
			s.agentStarted(child, id)
			break
		}
		output := v2ToolOutputText(state)
		call.Output = &output
	case "error":
		output := v2ToolOutputText(state)
		if output == "" {
			output = v2ErrorMessage(state)
		}
		isError := true
		call.Output, call.IsError = &output, &isError
	}
	s.toolCalls = append(s.toolCalls, call)
	s.blocks = append(s.blocks, model.ToolUseBlock(id))
}

// finish drops empty text and thinking blocks and returns the reply; text
// blocks are joined with blank lines.
func (s *v2TurnState) finish() v2TurnResult {
	var blocks []model.ContentBlock
	var texts []string
	for _, b := range s.blocks {
		if v2BlockText(b) == "" && b.Type != model.BlockToolUse {
			continue
		}
		blocks = append(blocks, b)
		if b.Type == model.BlockText {
			texts = append(texts, b.Text)
		}
	}
	return v2TurnResult{
		content:       strings.Join(texts, "\n\n"),
		contentBlocks: mergeConsecutiveThinking(blocks),
		toolCalls:     s.toolCalls,
		usage:         s.usage,
	}
}

// v2PermissionRequest is a 2.x permission request (permission.asked data,
// or an item of the session's pending permission list) in Jean's shape.
func v2PermissionRequest(data any, workingDir *string) model.OpenCodePermissionRequest {
	request := model.OpenCodePermissionRequest{
		RequestID:         str(data, "id"),
		OpencodeSessionID: str(data, "sessionID"),
		Permission:        str(data, "action"),
		Patterns:          v2Strings(data, "resources"),
		Always:            v2Strings(data, "save"),
		WorkingDir:        workingDir,
		APIVersion:        "v2",
	}
	if metadata, ok := jsonGet(data, "metadata"); ok && metadata != nil {
		request.Metadata = toValue(metadata)
	}
	if toolCallID := str(jsonPath(data, "source"), "id"); toolCallID != "" {
		request.ToolCallID = &toolCallID
	}
	return request
}

// v2Strings is the string items of value[key], empty when it is no array.
func v2Strings(v any, key string) []string {
	items, ok := jsonStrings(v, key)
	if !ok {
		return []string{}
	}
	return items
}

// v2TurnFromHistory rebuilds a turn from session history (newest first)
// after it ran while Jean was closed. promptID is the inbox id of the
// turn's prompt; 2.x also uses it as the id of the user message. ok is
// false while the session has not reached idle after the prompt.
func v2TurnFromHistory(messages []any, promptID string) (v2Outcome, v2TurnResult, bool) {
	if len(messages) == 0 || str(messages[0], "type") != "idle" {
		return v2Outcome{}, v2TurnResult{}, false
	}
	latest := messages[0]
	newer := messages
	found := false
	for i, message := range messages {
		if str(message, "id") == promptID {
			newer, found = messages[:i], true
			break
		}
	}
	if !found {
		log.Printf("OpenCode: prompt %s is not in the history window", promptID)
	}
	var outcome v2Outcome
	switch str(latest, "outcome") {
	case "succeeded":
		outcome = v2Outcome{kind: v2Succeeded}
	case "interrupted":
		outcome = v2Outcome{kind: v2Interrupted}
	default:
		message := "OpenCode run failed"
		for _, m := range newer {
			if _, hasError := jsonGet(m, "error"); hasError {
				message = v2ErrorMessage(m)
				break
			}
		}
		outcome = v2Outcome{kind: v2Failed, error: message}
	}
	state := newV2TurnState("")
	for i := len(newer) - 1; i >= 0; i-- {
		message := newer[i]
		if report, ok := v2ParseAgentReport(message); ok {
			state.agentReported(report)
			continue
		}
		if str(message, "type") != "assistant" {
			continue
		}
		if tokens, ok := jsonGet(message, "tokens"); ok {
			state.usage = v2UsageFromTokens(tokens, message)
		}
		content, _ := jsonGet(message, "content")
		items, _ := content.([]any)
		for _, item := range items {
			text := str(item, "text")
			switch str(item, "type") {
			case "text":
				state.blocks = append(state.blocks, model.TextBlock(text))
			case "reasoning":
				state.blocks = append(state.blocks, model.ThinkingBlock(text))
			case "tool":
				state.historyTool(item)
			}
		}
	}
	return outcome, state.finish(), true
}

func v2PartKindOf(eventType string) v2PartKind {
	if strings.HasPrefix(eventType, "session.reasoning.") {
		return v2PartReasoning
	}
	return v2PartText
}

func v2BlockText(b model.ContentBlock) string {
	switch b.Type {
	case model.BlockText:
		return b.Text
	case model.BlockThinking:
		return b.Thinking
	}
	return ""
}
