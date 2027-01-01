package store

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// ToolResultContentToString extracts the text of a tool_result "content"
// field: a string as is, an array of blocks as its text blocks joined by
// newlines (Task/Agent reports), with "[image]" for image blocks. Anything
// else is "".
func ToolResultContentToString(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			switch t, _ := jsonStr(item, "type"); t {
			case "text":
				if s, ok := jsonStr(item, "text"); ok {
					parts = append(parts, s)
				}
			case "image":
				parts = append(parts, "[image]")
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// ToolResultIsError is true only for a tool_result flagged "is_error": true;
// nil otherwise, so it serializes as an absent field.
func ToolResultIsError(block any) *bool {
	if jsonTrue(block, "is_error") {
		return core.Ptr(true)
	}
	return nil
}

type subagentTotals struct{ totalTokens, toolUses, durationMs uint64 }

// claudeSubagentUpdate reads the Claude subagent update one stream line
// carries, keyed by the parent Task/Agent tool use id. Live totals come from
// system task_progress (and task_notification with usage); final totals and
// the resolved model from the tool_use_result on the Task/Agent tool_result
// line; the live model from the subagent's own assistant lines, which carry
// no totals.
func claudeSubagentUpdate(msg any) (id string, totals *subagentTotals, model *string, ok bool) {
	nonEmpty := func(v any, key string) *string {
		if s, ok := jsonStr(v, key); ok && s != "" {
			return &s
		}
		return nil
	}
	switch t, _ := jsonStr(msg, "type"); t {
	case "system":
		subtype, _ := jsonStr(msg, "subtype")
		if subtype != "task_progress" && subtype != "task_notification" {
			return
		}
		toolUseID, has := jsonStr(msg, "tool_use_id")
		if !has || !jsonHas(msg, "usage") {
			return
		}
		usage := jsonField(msg, "usage")
		total, has := jsonU64(usage, "total_tokens")
		if !has {
			return
		}
		uses, _ := jsonU64(usage, "tool_uses")
		duration, _ := jsonU64(usage, "duration_ms")
		return toolUseID, &subagentTotals{total, uses, duration}, nil, true
	case "assistant":
		parent, has := jsonStr(msg, "parent_tool_use_id")
		if !has || !jsonHas(msg, "message") {
			return
		}
		m := nonEmpty(jsonField(msg, "message"), "model")
		if m == nil {
			return
		}
		return parent, nil, m, true
	case "user":
		var result any
		switch {
		case jsonHas(msg, "tool_use_result"):
			result = jsonField(msg, "tool_use_result")
		case jsonHas(msg, "toolUseResult"):
			result = jsonField(msg, "toolUseResult")
		default:
			return
		}
		total, has := jsonU64(result, "totalTokens")
		if !has {
			return
		}
		blocks, has := jsonArr(jsonField(msg, "message"), "content")
		if !has {
			return
		}
		var block any
		for _, b := range blocks {
			if bt, _ := jsonStr(b, "type"); bt == "tool_result" {
				block = b
				break
			}
		}
		toolUseID, has := jsonStr(block, "tool_use_id")
		if block == nil || !has {
			return
		}
		uses, _ := jsonU64(result, "totalToolUseCount")
		duration, _ := jsonU64(result, "totalDurationMs")
		return toolUseID, &subagentTotals{total, uses, duration}, nonEmpty(result, "resolvedModel"), true
	}
	return
}

// ApplyClaudeSubagentUsage merges one stream line's Claude subagent update
// into the matching Task/Agent tool call. It returns the tool use id and the
// new usage when the usage changed. Shared by live streaming and history
// rebuild.
func ApplyClaudeSubagentUsage(toolCalls []model.ToolCall, msg any) (string, model.SubagentUsage, bool) {
	id, totals, subModel, ok := claudeSubagentUpdate(msg)
	if !ok {
		return "", model.SubagentUsage{}, false
	}
	var tc *model.ToolCall
	for i := range toolCalls {
		if toolCalls[i].ID == id {
			tc = &toolCalls[i]
			break
		}
	}
	if tc == nil {
		return "", model.SubagentUsage{}, false
	}
	prev := tc.SubagentUsage
	var next model.SubagentUsage
	switch {
	case totals != nil:
		next = model.SubagentUsage{TotalTokens: totals.totalTokens, ToolUses: totals.toolUses, DurationMs: totals.durationMs}
	case prev != nil:
		next = model.SubagentUsage{TotalTokens: prev.TotalTokens, ToolUses: prev.ToolUses, DurationMs: prev.DurationMs}
	}
	next.Model = subModel
	if next.Model == nil && prev != nil {
		next.Model = clonePtr(prev.Model)
	}
	if prev != nil && sameSubagentUsage(*prev, next) {
		return "", model.SubagentUsage{}, false
	}
	tc.SubagentUsage = &next
	return id, next, true
}

func sameSubagentUsage(a, b model.SubagentUsage) bool {
	if a.TotalTokens != b.TotalTokens || a.ToolUses != b.ToolUses || a.DurationMs != b.DurationMs {
		return false
	}
	if a.Model == nil || b.Model == nil {
		return a.Model == b.Model
	}
	return *a.Model == *b.Model
}

// parseISO8601Ms reads "YYYY-MM-DDTHH:MM:SS(.fff)?Z" as Unix milliseconds,
// like the small parser in parse_run_to_message.
func parseISO8601Ms(s string) (uint64, bool) {
	part := func(a, b int) (int64, bool) {
		n, err := strconv.ParseInt(s[a:b], 10, 64)
		return n, err == nil
	}
	if len(s) < 19 {
		return 0, false
	}
	year, ok1 := part(0, 4)
	month, ok2 := part(5, 7)
	day, ok3 := part(8, 10)
	hour, ok4 := part(11, 13)
	minute, ok5 := part(14, 16)
	second, ok6 := part(17, 19)
	if !(ok1 && ok2 && ok3 && ok4 && ok5 && ok6) {
		return 0, false
	}
	var ms int64
	if len(s) > 19 && s[19] == '.' {
		idx := 20
		end := idx
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if frac, ok := part(idx, end); ok {
			switch digits := end - idx; digits {
			case 1:
				ms = frac * 100
			case 2:
				ms = frac * 10
			case 3:
				ms = frac
			default:
				ms = frac / int64(math.Pow10(digits-3))
			}
		}
	}
	// Days since the epoch (civil_from_days).
	y := year
	if month <= 2 {
		y--
	}
	era := floorDiv(y, 400)
	yoe := y - era*400
	shift := int64(9)
	if month > 2 {
		shift = -3
	}
	doy := (153*(month+shift)+2)/5 + day - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	days := era*146097 + doe - 719468
	totalSecs := days*86400 + hour*3600 + minute*60 + second
	return uint64(totalSecs*1000 + ms), true
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func saturatingAdd(a, b uint64) uint64 {
	if a > math.MaxUint64-b {
		return math.MaxUint64
	}
	return a + b
}

// blockingToolNames are the tools that park a session on the user.
func isBlockingTool(name string) bool {
	return name == "AskUserQuestion" || name == "ExitPlanMode" || name == "CodexPlan" || name == "question"
}

// TurnSeparator is the text to put before the first text of a later turn in
// the same run, so it does not join the last line of the turn before it.
func TurnSeparator(blocks []model.ContentBlock) string {
	if n := len(blocks); n > 0 && blocks[n-1].Type == model.BlockText {
		return "\n\n"
	}
	return ""
}

// IsFinalTaskStatus reports whether a task_notification status ends the
// background task. The CLI reports "stopped" for a Monitor it killed at its
// timeout.
func IsFinalTaskStatus(status string) bool {
	switch status {
	case "completed", "error", "timeout", "stopped", "failed", "killed":
		return true
	}
	return false
}

// monitorArms tracks armed Monitor tool calls in arming order. The oldest
// armed Monitor is the event target.
type monitorArms struct {
	order    []string
	finished map[string]bool // id -> initial turn finished
}

func (a *monitorArms) arm(id string) {
	if _, ok := a.finished[id]; !ok {
		a.order = append(a.order, id)
	}
	a.finished[id] = false
}

func (a *monitorArms) has(id string) bool { _, ok := a.finished[id]; return ok }

func (a *monitorArms) disarm(id string) {
	if !a.has(id) {
		return
	}
	delete(a.finished, id)
	for i, o := range a.order {
		if o == id {
			a.order = append(a.order[:i:i], a.order[i+1:]...)
			break
		}
	}
}

// setFinished marks whether the turn that armed the Monitors ended.
func (a *monitorArms) setFinished(finished bool) {
	for id := range a.finished {
		a.finished[id] = finished
	}
}

func (a *monitorArms) anyFinished() bool {
	for _, f := range a.finished {
		if f {
			return true
		}
	}
	return false
}

// isClaudeStreamEventLine reports a partial-message line ({"type":
// "stream_event"}) or a subagent heartbeat ("tool_progress") without decoding
// it. History has no use for them, and they are most of the lines of a long
// run. A line with a timestamp is still decoded: timestamps date Monitor
// events.
func isClaudeStreamEventLine(line string) bool {
	return (strings.HasPrefix(line, `{"type":"stream_event"`) || strings.HasPrefix(line, `{"type":"tool_progress"`)) &&
		!strings.Contains(line, `"timestamp"`)
}

// claudeRunParser rebuilds the assistant message of a Claude run line by
// line, as the live Claude parser built it. message can be called between
// lines: a run that still streams is parsed further from where the last load
// stopped (runparse.go).
type claudeRunParser struct {
	userMessage string
	content     string
	toolCalls   []model.ToolCall
	toolIndex   map[string]int // first call with an id -> index in toolCalls
	blocks      []model.ContentBlock
	// Tool IDs that got error results: denied blocking tools that Claude
	// retried are filtered out by message.
	erroredIDs     map[string]bool
	erroredOutputs map[string]string
	// OpenCode echoes the prompt as the first text block; skip it once.
	skippedPromptEcho bool
	// Monitor gating, as in the live stream: once an armed Monitor's first
	// turn finished, assistant text is a per-notification wake-up and goes
	// to the Monitor's event log ("<unix_ms>|<text>" lines, which the UI
	// reads from tool_call.output after a reload), not into the reply.
	arms monitorArms
	// turnEnded: a result came and no chat text since.
	turnEnded bool
	eventLog  map[string][]string
	lastMs    uint64
	// partial is the text block the CLI streams now.
	partial partialText
}

// partialText holds the delta lines of a text block whose complete message is
// not in the log yet, or never came (cancel, crash). They are decoded only
// when a message is built: history has thousands of them.
type partialText struct {
	open   bool
	deltas []string
}

// line takes one stream_event line. Quotes inside streamed text are escaped,
// so the substrings match JSON keys only.
func (t *partialText) line(line string, streamable bool) {
	if strings.Contains(line, `"parent_tool_use_id":"`) {
		return
	}
	switch {
	case strings.Contains(line, `"type":"text_delta"`):
		if t.open {
			t.deltas = append(t.deltas, line)
		}
	case strings.Contains(line, `"type":"message_start"`):
		*t = partialText{}
	case strings.Contains(line, `"type":"content_block_start"`) && strings.Contains(line, `"content_block":{"type":"text"`):
		*t = partialText{open: streamable}
	}
}

func (t *partialText) text() string {
	var b strings.Builder
	for _, line := range t.deltas {
		if msg, ok := parseLine(line); ok {
			b.WriteString(jsonStrOr(jsonField(jsonField(msg, "event"), "delta"), "text", ""))
		}
	}
	if text := b.String(); !MayBeHiddenClaudeText(text) {
		return text
	}
	return ""
}

// MayBeHiddenClaudeText reports whether a text that still streams can become
// one Jean does not show: the CLI's "(no content)" placeholder or a compaction
// summary.
func MayBeHiddenClaudeText(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix("(no content)", trimmed) ||
		strings.HasPrefix(model.ClaudeCompactionSummaryPrefix, trimmed) ||
		model.IsClaudeCompactionSummaryText(text)
}

func newClaudeRunParser(run *model.RunEntry) *claudeRunParser {
	lastMs := run.StartedAt * 1000
	if run.StartedAt > math.MaxUint64/1000 {
		lastMs = math.MaxUint64
	}
	return &claudeRunParser{
		userMessage:    run.UserMessage,
		toolCalls:      []model.ToolCall{},
		toolIndex:      map[string]int{},
		blocks:         []model.ContentBlock{},
		erroredIDs:     map[string]bool{},
		erroredOutputs: map[string]string{},
		arms:           monitorArms{finished: map[string]bool{}},
		eventLog:       map[string][]string{},
		lastMs:         lastMs,
	}
}

func (p *claudeRunParser) addEvent(id, line string) {
	p.eventLog[id] = append(p.eventLog[id], strconv.FormatUint(p.lastMs, 10)+"|"+line)
}

// line applies one line of the run log.
func (p *claudeRunParser) line(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	if isClaudeStreamEventLine(line) {
		p.partial.line(line, len(p.arms.order) == 0)
		return
	}
	msg, ok := parseLine(line)
	if !ok {
		return
	}
	if jsonTrue(msg, "_run_meta") {
		return
	}
	// Reset per line: parallel Tasks would get the wrong parent otherwise.
	parent, hasParent := jsonStr(msg, "parent_tool_use_id")
	if ts, ok := jsonStr(msg, "timestamp"); ok {
		if ms, ok := parseISO8601Ms(ts); ok {
			p.lastMs = ms
		}
	}
	msgType := jsonStrOr(msg, "type", "")
	ApplyClaudeSubagentUsage(p.toolCalls, msg)

	switch msgType {
	case "steered_user_message":
		if text, ok := jsonStr(msg, "text"); ok {
			p.blocks = append(p.blocks, model.UserInputBlock(text))
			// The next turn answers the user; it is not a Monitor wake-up.
			p.arms.setFinished(false)
		}
	case "assistant":
		// A synthetic API-error message (top-level error code, not a
		// subagent): live streaming reports it as chat:error.
		if _, isErr := jsonStr(msg, "error"); isErr && !hasParent {
			return
		}
		// Subagent text and thinking are not part of the reply; its
		// tool calls are.
		isSubagent := hasParent
		inWakeup := p.arms.anyFinished()
		items, _ := jsonArr(jsonField(msg, "message"), "content")
		for _, block := range items {
			switch jsonStrOr(block, "type", "") {
			case "text":
				if isSubagent {
					continue
				}
				p.partial = partialText{}
				text, ok := jsonStr(block, "text")
				if !ok || text == "(no content)" || model.IsClaudeCompactionSummaryText(text) {
					continue
				}
				if !p.skippedPromptEcho && len(p.blocks) == 0 && strings.TrimSpace(text) == strings.TrimSpace(p.userMessage) {
					p.skippedPromptEcho = true
					continue
				}
				// Peel "[Monitor notification..." lines the CLI bakes
				// into assistant text off to the Monitor's event log.
				target, hasTarget := "", len(p.arms.order) > 0
				if hasTarget {
					target = p.arms.order[0]
				}
				chatBuf := ""
				flush := func() {
					if chatBuf != "" {
						if p.turnEnded {
							p.turnEnded = false
							chatBuf = TurnSeparator(p.blocks) + chatBuf
						}
						p.content += chatBuf
						p.blocks = append(p.blocks, model.TextBlock(chatBuf))
						chatBuf = ""
					}
				}
				for _, raw := range strings.SplitAfter(text, "\n") {
					if raw == "" {
						continue
					}
					trimmed := strings.TrimSuffix(raw, "\n")
					notification := strings.HasPrefix(strings.TrimLeftFunc(trimmed, isWhitespaceChar), "[Monitor notification")
					if notification || inWakeup {
						flush()
						if hasTarget {
							if l := strings.TrimSpace(trimmed); l != "" {
								p.addEvent(target, l)
							}
						}
					} else {
						chatBuf += raw
					}
				}
				flush()
			case "tool_use":
				id := jsonStrOr(block, "id", "")
				// The same tool_use can appear in more than one line;
				// keep the first, like the live parser.
				if _, seen := p.toolIndex[id]; seen && id != "" {
					continue
				}
				name := jsonStrOr(block, "name", "")
				if name == "Monitor" {
					p.arms.arm(id)
				}
				var parentID *string
				if hasParent {
					parentID = core.Ptr(parent)
				}
				if _, ok := p.toolIndex[id]; !ok {
					p.toolIndex[id] = len(p.toolCalls)
				}
				p.toolCalls = append(p.toolCalls, model.ToolCall{
					ID:              id,
					Name:            name,
					Input:           toValue(jsonField(block, "input")),
					ParentToolUseID: parentID,
				})
				p.blocks = append(p.blocks, model.ToolUseBlock(id))
			case "thinking":
				// Newer models emit an empty thinking block before the
				// real one; live streaming skips it.
				if t, ok := jsonStr(block, "thinking"); ok && t != "" && !isSubagent {
					p.blocks = append(p.blocks, model.ThinkingBlock(t))
				}
			}
		}
	case "user":
		items, _ := jsonArr(jsonField(msg, "message"), "content")
		for _, block := range items {
			if jsonStrOr(block, "type", "") != "tool_result" {
				continue
			}
			toolID := jsonStrOr(block, "tool_use_id", "")
			output := ""
			if jsonHas(block, "content") {
				output = ToolResultContentToString(jsonField(block, "content"))
			}
			isError := jsonTrue(block, "is_error")
			if isError && toolID != "" {
				p.erroredIDs[toolID] = true
				p.erroredOutputs[toolID] = output
			}
			// A Monitor that failed to start never sends events.
			if isError {
				p.arms.disarm(toolID)
			}
			// An armed Monitor's results go to its event log; its output
			// is filled from that log at the end.
			if p.arms.has(toolID) {
				if output != "" {
					p.addEvent(toolID, output)
				}
				continue
			}
			if i, ok := p.toolIndex[toolID]; ok {
				p.toolCalls[i].Output = core.Ptr(output)
				p.toolCalls[i].IsError = nil
				if isError {
					p.toolCalls[i].IsError = core.Ptr(true)
				}
			}
		}
	case "result":
		// Each result closes a turn: later text from armed Monitors is
		// wake-up text.
		p.arms.setFinished(true)
		p.turnEnded = true
		if d, ok := jsonU64(msg, "duration_ms"); ok {
			p.lastMs = saturatingAdd(p.lastMs, d)
		}
		// Use the result text if the content was missed. Error results
		// are failures, not reply text.
		if p.content == "" && !jsonTrue(msg, "is_error") {
			if r, ok := jsonStr(msg, "result"); ok {
				p.content = r
			}
		}
	case "system":
		subtype := jsonStrOr(msg, "subtype", "")
		toolID, hasToolID := jsonStr(msg, "tool_use_id")
		if hasToolID && p.arms.has(toolID) {
			if line := monitorLifecycleLine(subtype, msg); line != "" {
				p.addEvent(toolID, line)
			}
		}
		// A finished Monitor is disarmed, so a final summary turn after
		// it lands in the chat.
		if subtype == "task_notification" && hasToolID && IsFinalTaskStatus(jsonStrOr(msg, "status", "")) {
			p.arms.disarm(toolID)
		}
	}
}

// message is the message of the lines so far. It does not change the parser,
// and the caller owns the returned slices.
func (p *claudeRunParser) message(run *model.RunEntry) model.ChatMessage {
	toolCalls, blocks, content := slices.Clone(p.toolCalls), slices.Clone(p.blocks), p.content
	if text := p.partial.text(); text != "" {
		if p.turnEnded {
			text = TurnSeparator(blocks) + text
		}
		content += text
		blocks = append(blocks, model.TextBlock(text))
	}
	for i := range toolCalls {
		tc := &toolCalls[i]
		if tc.Name == "Monitor" && p.toolIndex[tc.ID] == i && len(p.eventLog[tc.ID]) > 0 {
			tc.Output = core.Ptr(strings.Join(p.eventLog[tc.ID], "\n"))
		}
	}

	toolCalls, blocks = dropErroredBlockingTools(toolCalls, blocks, p.erroredIDs, p.erroredOutputs)

	id := core.NewUUID()
	if run.AssistantMessageID != nil {
		id = *run.AssistantMessageID
	}
	timestamp := run.StartedAt
	if run.EndedAt != nil {
		timestamp = *run.EndedAt
	}
	return model.ChatMessage{
		ID:            id,
		Role:          model.RoleAssistant,
		Content:       content,
		Timestamp:     timestamp,
		ToolCalls:     toolCalls,
		ContentBlocks: blocks,
		Cancelled:     run.Cancelled,
		Recovered:     run.Recovered,
		Usage:         clonePtr(run.Usage),
	}
}

// ParseRunToMessage rebuilds the assistant message of a Claude run (and of
// any run in Claude's stream-json shape) from its JSONL lines. The session id
// is left empty for the caller.
func ParseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	p := newClaudeRunParser(run)
	for _, line := range lines {
		p.line(line)
	}
	return p.message(run), nil
}

// monitorLifecycleLine is the Monitor event-log line of a task_* system
// message, "" for none.
func monitorLifecycleLine(subtype string, msg any) string {
	switch subtype {
	case "task_started":
		if desc := jsonStrOr(msg, "description", ""); desc != "" {
			return "task started — " + desc
		}
		return "task started"
	case "task_updated":
		return "task " + jsonStrOr(jsonField(msg, "patch"), "status", "updated")
	case "task_notification":
		status := jsonStrOr(msg, "status", "update")
		if summary := jsonStrOr(msg, "summary", ""); summary != "" {
			return status + " — " + summary
		}
		return status
	}
	return ""
}

// dropErroredBlockingTools removes blocking tools (AskUserQuestion, plan
// approval) that got error results. Jean answers a denied blocking tool with
// an error, and Claude may retry it, which would show duplicate questions on
// recovery. Generic errors are dropped only while a non-errored blocking tool
// remains, never all of them: the last one may be the pending one. A tool the
// CLI reports as unavailable or not enabled has no UI to answer and is always
// dropped.
func dropErroredBlockingTools(toolCalls []model.ToolCall, blocks []model.ContentBlock, erroredIDs map[string]bool, erroredOutputs map[string]string) ([]model.ToolCall, []model.ContentBlock) {
	if len(erroredIDs) == 0 {
		return toolCalls, blocks
	}
	errored := map[string]bool{}
	for _, tc := range toolCalls {
		if isBlockingTool(tc.Name) && erroredIDs[tc.ID] {
			errored[tc.ID] = true
		}
	}
	unavailable := map[string]bool{}
	for id := range errored {
		if out, ok := erroredOutputs[id]; ok && (strings.Contains(out, "No such tool available") || strings.Contains(out, "not enabled in this context")) {
			unavailable[id] = true
		}
	}
	if len(unavailable) > 0 {
		toolCalls, blocks = removeTools(toolCalls, blocks, unavailable)
	}
	for id := range unavailable {
		delete(errored, id)
	}
	if len(errored) == 0 {
		return toolCalls, blocks
	}
	for _, tc := range toolCalls {
		if isBlockingTool(tc.Name) && !erroredIDs[tc.ID] {
			return removeTools(toolCalls, blocks, errored)
		}
	}
	return toolCalls, blocks
}

func removeTools(toolCalls []model.ToolCall, blocks []model.ContentBlock, ids map[string]bool) ([]model.ToolCall, []model.ContentBlock) {
	keptCalls := toolCalls[:0]
	for _, tc := range toolCalls {
		if !ids[tc.ID] {
			keptCalls = append(keptCalls, tc)
		}
	}
	keptBlocks := blocks[:0]
	for _, b := range blocks {
		if b.Type != model.BlockToolUse || !ids[b.ToolCallID] {
			keptBlocks = append(keptBlocks, b)
		}
	}
	return keptCalls, keptBlocks
}
