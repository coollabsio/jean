package transcript

import (
	"strings"
	"unicode"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/model"
)

// PlanToolName is the synthetic tool that carries a Codex plan.
const PlanToolName = "CodexPlan"

// Input is a tool call's input as a tree.
func Input(tc *model.ToolCall) any { return jv.FromValue(tc.Input) }

func findTool(toolCalls []model.ToolCall, id string) *model.ToolCall {
	for i := range toolCalls {
		if toolCalls[i].ID == id {
			return &toolCalls[i]
		}
	}
	return nil
}

// FindTool returns the tool call with id, nil when absent.
func FindTool(toolCalls []model.ToolCall, id string) *model.ToolCall { return findTool(toolCalls, id) }

func findPlanTool(toolCalls []model.ToolCall) *model.ToolCall {
	for i := range toolCalls {
		if toolCalls[i].Name == PlanToolName {
			return &toolCalls[i]
		}
	}
	return nil
}

func normalizePlanStatus(status string) string {
	if status == "inProgress" {
		return "in_progress"
	}
	return status
}

// PlanToolID is codex_plan_tool_id: turn-scoped, else item-scoped, else
// "codex-plan". "" is None.
func PlanToolID(turnID, itemID string) string {
	if turnID != "" {
		return "codex-plan-" + turnID
	}
	if itemID != "" {
		return "codex-plan-" + itemID
	}
	return "codex-plan"
}

// ResolvePlanToolID picks a stable CodexPlan id: the preferred one when a
// tool already has it, else any existing plan tool (so all plan events merge
// into one tool), else the preferred id. Rust: resolve_codex_plan_tool_id.
func ResolvePlanToolID(toolCalls []model.ToolCall, turnID, itemID string) string {
	preferred := PlanToolID(turnID, itemID)
	for _, tc := range toolCalls {
		if tc.Name == PlanToolName && tc.ID == preferred {
			return preferred
		}
	}
	if existing := findPlanTool(toolCalls); existing != nil {
		return existing.ID
	}
	return preferred
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// IsStatusOnlyPlanExplanation reports explanations like "Plan ready for
// approval" that carry no plan.
func IsStatusOnlyPlanExplanation(text string) bool {
	normalized := asciiLower(strings.TrimRight(strings.TrimSpace(text), ".! "))
	if normalized == "" {
		return true
	}
	if len(normalized) > 80 {
		return false
	}
	return strings.Contains(normalized, "ready for approval") ||
		strings.Contains(normalized, "awaiting approval") ||
		(strings.Contains(normalized, "plan") &&
			(strings.Contains(normalized, "created") ||
				strings.Contains(normalized, "ready") ||
				strings.Contains(normalized, "complete") ||
				strings.Contains(normalized, "updated")))
}

func planInputBodyLen(input any) int {
	plan, ok := jv.Str(input, "plan")
	if !ok {
		return 0
	}
	plan = strings.TrimSpace(plan)
	if plan == "" || IsStatusOnlyPlanExplanation(plan) {
		return 0
	}
	return len(plan)
}

func planInputIsThin(input any) bool {
	if planInputBodyLen(input) >= 120 {
		return false
	}
	plan := strings.TrimSpace(jv.StrOr(input, "plan", ""))
	return len(plan) < 80 || IsStatusOnlyPlanExplanation(plan)
}

// CollapsePlanTools merges several CodexPlan tools (split turn/item ids)
// into the richest one. Rust: collapse_codex_plan_tools.
func CollapsePlanTools(toolCalls *[]model.ToolCall, blocks *[]model.ContentBlock) {
	var planIndices []int
	for i, tc := range *toolCalls {
		if tc.Name == PlanToolName {
			planIndices = append(planIndices, i)
		}
	}
	if len(planIndices) <= 1 {
		return
	}
	tcs := *toolCalls
	bestIdx, bestScore := planIndices[0], -1
	for _, idx := range planIndices {
		input := Input(&tcs[idx])
		body := planInputBodyLen(input)
		preview := 0
		if s, ok := jv.Str(input, "plan_preview"); ok {
			preview = len(s)
		}
		steps := len(jv.Arr(input, "steps"))
		if score := body*10 + preview + steps*5; score > bestScore {
			bestScore, bestIdx = score, idx
		}
	}

	keepID := tcs[bestIdx].ID
	merged := Input(&tcs[bestIdx])
	for _, idx := range planIndices {
		if idx == bestIdx {
			continue
		}
		other := Input(&tcs[idx])
		planText := nonEmptyStr(other, "plan")
		planPreview := nonEmptyStr(other, "plan_preview")
		var explanation *string
		if s, ok := jv.Str(other, "explanation"); ok && s != "" && !IsStatusOnlyPlanExplanation(s) {
			explanation = &s
		}
		var steps []any
		hasSteps := false
		if a, ok := jv.AsArr(jv.Get(other, "steps")); ok {
			steps, hasSteps = a, true
		}
		incoming := 0
		if planText != nil {
			incoming = len(*planText)
		}
		var planToMerge *string
		if incoming > planInputBodyLen(merged) {
			planToMerge = planText
		}
		merged = MergePlanInput(merged, planToMerge, planPreview, explanation, steps, hasSteps)
	}

	drop := map[string]bool{}
	for _, idx := range planIndices {
		if idx != bestIdx {
			drop[tcs[idx].ID] = true
		}
	}
	if tc := findTool(tcs, keepID); tc != nil {
		tc.Input = jv.ToValue(merged)
	}
	kept := tcs[:0]
	for _, tc := range tcs {
		if !drop[tc.ID] {
			kept = append(kept, tc)
		}
	}
	*toolCalls = kept
	keptBlocks := (*blocks)[:0]
	for _, b := range *blocks {
		if !(b.Type == model.BlockToolUse && drop[b.ToolCallID]) {
			keptBlocks = append(keptBlocks, b)
		}
	}
	*blocks = keptBlocks
	MoveToolBlockToEnd(blocks, keepID)
}

func nonEmptyStr(v any, key string) *string {
	if s, ok := jv.Str(v, key); ok && s != "" {
		return &s
	}
	return nil
}

// EnrichThinPlan promotes richer assistant text into a thin CodexPlan body
// (for YOLO and new-worktree handoff). Rust: enrich_thin_codex_plan.
func EnrichThinPlan(toolCalls *[]model.ToolCall, blocks *[]model.ContentBlock, fullContent string) {
	CollapsePlanTools(toolCalls, blocks)
	if strings.TrimSpace(fullContent) == "" {
		return
	}
	tc := findPlanTool(*toolCalls)
	if tc == nil {
		return
	}
	input := Input(tc)
	if !planInputIsThin(input) {
		return
	}
	candidate := strings.TrimSpace(fullContent)
	if _, plan, ok := ExtractPlainTextPlanSections(fullContent); ok {
		candidate = plan
	}
	if len(candidate) < 80 || IsStatusOnlyPlanExplanation(candidate) {
		return
	}
	if len(candidate) <= planInputBodyLen(input) {
		return
	}
	toolID := tc.ID
	merged := MergePlanInput(input, &candidate, nil, nil, nil, false)
	UpsertPlanToolCall(toolCalls, blocks, toolID, merged)
	trimmedFull, trimmedCandidate := strings.TrimSpace(fullContent), strings.TrimSpace(candidate)
	kept := (*blocks)[:0]
	for _, b := range *blocks {
		if b.Type == model.BlockText {
			t := strings.TrimSpace(b.Text)
			if t == trimmedFull || t == trimmedCandidate {
				continue
			}
		}
		kept = append(kept, b)
	}
	*blocks = kept
}

// PushUniqueText appends trimmed text unless target already contains it.
func PushUniqueText(target *string, text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	if *target == "" || !strings.Contains(*target, trimmed) {
		*target += trimmed
	}
}

func textFromContentBlock(block any) (string, bool) {
	switch jv.StrOr(block, "type", "") {
	case "text", "output_text":
		if s, ok := jv.Str(block, "text"); ok {
			if t := strings.TrimSpace(s); t != "" {
				return t, true
			}
		}
	}
	return "", false
}

// AgentMessageText is the text of an agentMessage item (its text plus text
// content blocks). Rust: extract_agent_message_text.
func AgentMessageText(item any) (string, bool) {
	var out string
	if s, ok := jv.Str(item, "text"); ok {
		PushUniqueText(&out, s)
	}
	for _, block := range jv.Arr(item, "content") {
		if s, ok := textFromContentBlock(block); ok {
			PushUniqueText(&out, s)
		}
	}
	return out, out != ""
}

// TurnOutputText is the text of a turn's output. Rust:
// extract_text_from_turn_output.
func TurnOutputText(value any) (string, bool) {
	var out string
	switch t := value.(type) {
	case string:
		PushUniqueText(&out, t)
	case []any:
		for _, item := range t {
			if s, ok := textFromContentBlock(item); ok {
				PushUniqueText(&out, s)
			}
		}
	case map[string]any:
		if s, ok := jv.Str(t, "text"); ok {
			PushUniqueText(&out, s)
		}
		for _, block := range jv.Arr(t, "content") {
			if s, ok := textFromContentBlock(block); ok {
				PushUniqueText(&out, s)
			}
		}
	}
	return out, out != ""
}

// extractProposedPlanSections reads Codex's <proposed_plan> block: the text
// before it ("" for None) and the plan body.
func extractProposedPlanSections(text string) (before, plan string, ok bool) {
	const open, close = "<proposed_plan>", "</proposed_plan>"
	normalized := strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n")
	if normalized == "" {
		return "", "", false
	}
	openIdx := strings.Index(normalized, open)
	if openIdx < 0 {
		return "", "", false
	}
	afterOpen := openIdx + len(open)
	closeRel := strings.Index(normalized[afterOpen:], close)
	if closeRel < 0 {
		return "", "", false
	}
	body := strings.TrimSpace(normalized[afterOpen : afterOpen+closeRel])
	if body == "" {
		return "", "", false
	}
	return strings.TrimSpace(normalized[:openIdx]), body, true
}

// ExtractPlainTextPlanSections finds a plan in final-answer text: a
// <proposed_plan> block, else a structured "Plan:" section. before is ""
// when there is no text before the plan.
func ExtractPlainTextPlanSections(text string) (before, plan string, ok bool) {
	if before, plan, ok := extractProposedPlanSections(text); ok {
		return before, plan, true
	}
	normalized := strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n")
	if normalized == "" {
		return "", "", false
	}
	planStart := -1
	if strings.HasPrefix(normalized, "Plan:\n") {
		planStart = 0
	} else if idx := strings.LastIndex(normalized, "\nPlan:\n"); idx >= 0 {
		planStart = idx + 1
	}
	if planStart < 0 {
		return "", "", false
	}
	beforePlan := strings.TrimSpace(normalized[:planStart])
	planText := strings.TrimSpace(normalized[planStart:])
	body := ""
	if rest, found := strings.CutPrefix(planText, "Plan:"); found {
		body = strings.TrimSpace(rest)
	}
	structured := false
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimLeftFunc(strings.TrimSuffix(line, "\r"), unicode.IsSpace)
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") ||
			(trimmed != "" && trimmed[0] >= '0' && trimmed[0] <= '9') {
			structured = true
			break
		}
	}
	if body == "" || !structured {
		return "", "", false
	}
	return beforePlan, planText, true
}

// HasPlanTool reports a CodexPlan tool call.
func HasPlanTool(toolCalls []model.ToolCall) bool { return findPlanTool(toolCalls) != nil }

// EnsurePlainTextPlanTool turns a plan written as final-answer text into a
// CodexPlan tool when the turn has none. It reports whether it added one.
func EnsurePlainTextPlanTool(toolCalls *[]model.ToolCall, blocks *[]model.ContentBlock, text string) bool {
	if HasPlanTool(*toolCalls) {
		return false
	}
	before, plan, ok := ExtractPlainTextPlanSections(text)
	if !ok {
		return false
	}
	hadText := false
	for _, b := range *blocks {
		if b.Type == model.BlockText && strings.TrimSpace(b.Text) != "" {
			hadText = true
			break
		}
	}
	if !hadText {
		if before != "" {
			*blocks = append(*blocks, model.TextBlock(before))
		}
		*blocks = append(*blocks, model.TextBlock(plan))
	}
	toolID := PlanToolID("", "plain-text-final-answer")
	input := MergePlanInput(nil, &plan, nil, nil, nil, false)
	UpsertPlanToolCall(toolCalls, blocks, toolID, input)
	return true
}

// NormalizeCollabToolName maps Codex collab tool names to Jean's.
func NormalizeCollabToolName(collabTool string) string {
	switch collabTool {
	case "spawnAgent", "spawn_agent":
		return "SpawnAgent"
	case "sendInput", "send_input":
		return "SendInput"
	case "resumeAgent", "resume_agent":
		return "ResumeAgent"
	case "wait":
		return "WaitForAgents"
	case "closeAgent", "close_agent":
		return "CloseAgent"
	}
	return collabTool
}

// MergePlanInput updates a CodexPlan input. existing nil starts from {}; a
// non-object existing yields {}. nil pointers and hasSteps=false are Rust's
// None. Rust: merge_codex_plan_input.
func MergePlanInput(existing any, planText, planPreview, explanation *string, steps []any, hasSteps bool) any {
	var obj map[string]any
	if existing == nil {
		obj = map[string]any{}
	} else {
		m, ok := jv.Clone(existing).(map[string]any)
		if !ok {
			return map[string]any{}
		}
		obj = m
	}
	obj["source"] = "codex"
	if explanation != nil {
		obj["explanation"] = *explanation
	}
	if hasSteps {
		normalized := make([]any, 0, len(steps))
		for _, step := range steps {
			status := "pending"
			if s, ok := jv.Str(step, "status"); ok {
				status = normalizePlanStatus(s)
			}
			normalized = append(normalized, map[string]any{
				"step":   jv.StrOr(step, "step", ""),
				"status": status,
			})
		}
		obj["steps"] = normalized
	}
	if planText != nil && *planText != "" {
		obj["plan"] = *planText
		delete(obj, "plan_preview")
	} else if planPreview != nil && *planPreview != "" {
		obj["plan_preview"] = *planPreview
	}
	return obj
}

// UpsertPlanToolCall sets the input of the plan tool toolID (moving its
// block to the end) or adds it. It reports whether it added the tool.
func UpsertPlanToolCall(toolCalls *[]model.ToolCall, blocks *[]model.ContentBlock, toolID string, input any) bool {
	if existing := findTool(*toolCalls, toolID); existing != nil {
		existing.Input = jv.ToValue(input)
		MoveToolBlockToEnd(blocks, toolID)
		return false
	}
	*toolCalls = append(*toolCalls, model.ToolCall{ID: toolID, Name: PlanToolName, Input: jv.ToValue(input)})
	*blocks = append(*blocks, model.ToolUseBlock(toolID))
	return true
}

// MoveToolBlockToEnd moves the tool's block (adding it if missing) to the end.
func MoveToolBlockToEnd(blocks *[]model.ContentBlock, toolID string) {
	kept := (*blocks)[:0]
	for _, b := range *blocks {
		if !(b.Type == model.BlockToolUse && b.ToolCallID == toolID) {
			kept = append(kept, b)
		}
	}
	*blocks = append(kept, model.ToolUseBlock(toolID))
}
