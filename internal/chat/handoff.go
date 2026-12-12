package chat

import (
	"fmt"
	"log"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Provider-switch handoff: when a session moves to another backend (or Claude
// profile), the new provider has none of the conversation, so Jean prepends
// its own history to the prompt in a hidden block.

const (
	handoffOpenTag          = "<jean_provider_switch_handoff>"
	handoffCloseTag         = "</jean_provider_switch_handoff>"
	truncatedHistoryMarker  = "[truncated older Jean history]"
	handoffHistoryRunLimit  = 40
	handoffHistoryMaxChars  = 60_000
	handoffRoleUser         = "User"
	handoffRoleAssistant    = "Assistant"
	handoffSteeredUserLabel = "[steered user input] "
)

// tailChars is the last maxChars characters (Unicode scalar values) of s.
func tailChars(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	count := utf8.RuneCountInString(s)
	if count <= maxChars {
		return s
	}
	runes := []rune(s)
	return string(runes[count-maxChars:])
}

func headChars(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	return string(runes[:maxChars])
}

func shouldInjectHandoff(previous *model.Backend, current model.Backend) bool {
	return previous != nil && *previous != current
}

// latestCompletedBackend is the backend of the last finished run. Runs from
// before the backend field existed are recognized by their ids and model.
func latestCompletedBackend(metadata *model.SessionMetadata) *model.Backend {
	run := lastFinishedRun(metadata, func(*model.RunEntry) bool { return true })
	if run == nil {
		return nil
	}
	if run.Backend != nil {
		return core.Ptr(*run.Backend)
	}
	modelIs := func(test func(string) bool) bool { return run.Model != nil && test(*run.Model) }
	switch {
	case run.CursorChatID != nil || modelIs(store.IsCursorModel):
		return core.Ptr(model.BackendCursor)
	case run.CodexThreadID != nil || modelIs(store.IsCodexModel):
		return core.Ptr(model.BackendCodex)
	case modelIs(store.IsOpencodeModel):
		return core.Ptr(model.BackendOpencode)
	case modelIs(store.IsPiModel):
		return core.Ptr(model.BackendPi)
	case modelIs(func(m string) bool { return strings.HasPrefix(m, "commandcode/") }):
		return core.Ptr(model.BackendCommandcode)
	case run.GrokSessionID != nil || modelIs(store.IsGrokModel):
		return core.Ptr(model.BackendGrok)
	case run.KimiSessionID != nil || modelIs(store.IsKimiModel):
		return core.Ptr(model.BackendKimi)
	case run.AntigravitySessionID != nil || modelIs(store.IsAntigravityModel):
		return core.Ptr(model.BackendAntigravity)
	case run.MuseSessionID != nil || modelIs(store.IsMuseModel):
		return core.Ptr(model.BackendMuse)
	case run.ClaudeSessionID != nil:
		return core.Ptr(model.BackendClaude)
	}
	return nil
}

// latestCompletedCustomProfile is the Claude profile of the last finished
// Claude run.
func latestCompletedCustomProfile(metadata *model.SessionMetadata) *string {
	run := lastFinishedRun(metadata, func(run *model.RunEntry) bool {
		return run.Backend != nil && *run.Backend == model.BackendClaude
	})
	if run == nil || run.CustomProfileName == nil {
		return nil
	}
	return core.Ptr(*run.CustomProfileName)
}

func lastFinishedRun(metadata *model.SessionMetadata, match func(*model.RunEntry) bool) *model.RunEntry {
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := &metadata.Runs[i]
		switch run.Status {
		case model.RunCompleted, model.RunCancelled, model.RunCrashed:
			if match(run) {
				return run
			}
		}
	}
	return nil
}

func shouldInjectClaudeProfileHandoff(current model.Backend, previous *model.Backend, previousProfile, currentProfile *string) bool {
	return current == model.BackendClaude && previous != nil && *previous == model.BackendClaude &&
		!equalOptional(previousProfile, currentProfile)
}

// messageTextForHandoff is the message text, else its text and steered-input
// blocks, plus a short list of the tools it used.
func messageTextForHandoff(message *model.ChatMessage) string {
	if content := strings.TrimSpace(message.Content); content != "" {
		return content
	}
	var parts []string
	for _, block := range message.ContentBlocks {
		text := strings.TrimSpace(block.Text)
		switch {
		case text == "":
		case block.Type == model.BlockText:
			parts = append(parts, text)
		case block.Type == model.BlockUserInput:
			parts = append(parts, handoffSteeredUserLabel+text)
		}
	}
	var tools []string
	for _, call := range message.ToolCalls {
		if call.Name != "" {
			tools = append(tools, call.Name)
		}
	}
	if len(tools) > 0 {
		parts = append(parts, "[tools used: "+strings.Join(tools, ", ")+"]")
	}
	return strings.Join(parts, "\n")
}

// formatHandoffHistory renders "Role: text" lines, newest kept first when
// the history exceeds maxChars, with a marker for what was cut.
func formatHandoffHistory(messages []model.ChatMessage, maxChars int) string {
	var rendered []string
	for i := range messages {
		body := strings.TrimSpace(messageTextForHandoff(&messages[i]))
		if body == "" {
			continue
		}
		role := handoffRoleUser
		if messages[i].Role == model.RoleAssistant {
			role = handoffRoleAssistant
		}
		rendered = append(rendered, role+": "+body)
	}

	var selected []string
	total := 0
	truncated := false
	for i := len(rendered) - 1; i >= 0; i-- {
		line := rendered[i]
		next := utf8.RuneCountInString(line)
		if len(selected) > 0 {
			next += 2
		}
		if len(selected) > 0 && total+next > maxChars {
			truncated = true
			break
		}
		if len(selected) == 0 && next > maxChars {
			selected = append(selected, tailChars(line, maxChars))
			truncated = true
			break
		}
		total += next
		selected = append(selected, line)
	}
	for i, j := 0, len(selected)-1; i < j; i, j = i+1, j-1 {
		selected[i], selected[j] = selected[j], selected[i]
	}
	history := strings.Join(selected, "\n\n")
	if !truncated {
		return history
	}
	if history == "" {
		return tailChars(truncatedHistoryMarker, maxChars)
	}
	prefix := truncatedHistoryMarker + "\n\n"
	prefixChars := utf8.RuneCountInString(prefix)
	if prefixChars >= maxChars {
		return headChars(prefix, maxChars)
	}
	return prefix + tailChars(history, maxChars-prefixChars)
}

// formatHandoffHistoryFromRuns is the fallback when the run logs cannot be
// read: user prompts from run metadata and a note per assistant reply.
func formatHandoffHistoryFromRuns(runs []model.RunEntry, maxChars int) string {
	var messages []model.ChatMessage
	start := max(len(runs)-handoffHistoryRunLimit, 0)
	for i := start; i < len(runs); i++ {
		run := &runs[i]
		if !run.IsRenderableInChatHistory() {
			continue
		}
		if text := strings.TrimSpace(run.UserMessage); text != "" {
			messages = append(messages, model.ChatMessage{ID: run.UserMessageID, Role: model.RoleUser, Content: text})
		}
		if run.RendersAssistantMessage() {
			backend := "unknown"
			if run.Backend != nil {
				backend = run.Backend.String()
			}
			modelName := "unknown-model"
			if run.Model != nil {
				modelName = *run.Model
			}
			messages = append(messages, model.ChatMessage{
				ID:   fmt.Sprintf("handoff-assistant-%d", i),
				Role: model.RoleAssistant,
				Content: fmt.Sprintf("[assistant reply via %s/%s; status=%s; full body unavailable in handoff fallback]",
					backend, modelName, string(run.Status)),
			})
		}
	}
	return formatHandoffHistory(messages, maxChars)
}

// buildHandoffHistoryText prefers the last 40 runs of rendered history and
// falls back to run metadata.
func buildHandoffHistoryText(rt *core.Runtime, sessionID string, metadata *model.SessionMetadata) string {
	limit := handoffHistoryRunLimit
	loaded, err := store.LoadSessionMessagesWindow(rt, sessionID, &limit, nil)
	if err == nil {
		if history := formatHandoffHistory(loaded.Messages, handoffHistoryMaxChars); strings.TrimSpace(history) != "" {
			return history
		}
		log.Printf("[Handoff] session=%s full message window was empty; falling back to run metadata", sessionID)
	} else {
		log.Printf("[Handoff] session=%s failed to load message window for handoff: %v; falling back to run metadata", sessionID, err)
	}
	if metadata == nil {
		return ""
	}
	fallback := formatHandoffHistoryFromRuns(metadata.Runs, handoffHistoryMaxChars)
	if strings.TrimSpace(fallback) == "" {
		log.Printf("[Handoff] session=%s run-metadata fallback also produced empty history (runs=%d)", sessionID, len(metadata.Runs))
	}
	return fallback
}

func buildHandoffPrompt(template string, previous, current model.Backend, history string) string {
	return fillHandoffTemplate(template, previous.String(), current.String(), history)
}

func buildClaudeProfileHandoffPrompt(template string, previousProfile, currentProfile *string, history string) string {
	profile := func(p *string) string {
		if p == nil {
			return "anthropic"
		}
		return *p
	}
	return fillHandoffTemplate(template, "claude/"+profile(previousProfile), "claude/"+profile(currentProfile), history)
}

// fillHandoffTemplate replaces the placeholders one after another, so text
// inserted for one placeholder is searched for the next.
func fillHandoffTemplate(template, previous, current, history string) string {
	out := strings.ReplaceAll(template, "{previous_backend}", previous)
	out = strings.ReplaceAll(out, "{current_backend}", current)
	return strings.ReplaceAll(out, "{history}", history)
}

func prependHiddenHandoff(userMessage, handoffPrompt string) string {
	return handoffOpenTag + "\n" + strings.TrimSpace(handoffPrompt) + "\n" + handoffCloseTag + "\n\n" + userMessage
}

func equalOptional(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

const interruptedTurnRequestMaxChars = 4_000

// withInterruptedTurnNote prepends a hidden note when the session's last run
// ended without finishing (crashed, or still Running after a Jean crash). The
// model's last complete context is then an older finished task, so a plain
// "continue" resumed that task instead of the interrupted one (#1021).
func withInterruptedTurnNote(metadata *model.SessionMetadata, message string) string {
	if metadata == nil || len(metadata.Runs) == 0 {
		return message
	}
	last := &metadata.Runs[len(metadata.Runs)-1]
	request := strings.TrimSpace(last.UserMessage)
	if request == "" || (last.Status != model.RunCrashed && last.Status != model.RunRunning) {
		return message
	}
	return "<jean_interrupted_turn>\n" +
		"Your previous turn in this session was interrupted before it finished. Its request was:\n\n" +
		headChars(request, interruptedTurnRequestMaxChars) + "\n\n" +
		"If the user asks you to continue or resume, continue that request from where it stopped. Check the current state first, because some of its work may be done. Do not continue an earlier, finished task.\n" +
		"</jean_interrupted_turn>\n\n" + message
}
