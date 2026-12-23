package preferences

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"unicode"
)

// migrateDefaultClaudeModel maps retired Claude model ids to their successors.
func migrateDefaultClaudeModel(model string) (string, bool) {
	switch model {
	case "claude-opus-4-7[1m]":
		return "claude-opus-4-8[1m]", true
	case "claude-opus-4-7[1m]-fast":
		return "claude-opus-4-8[1m]-fast", true
	case "claude-opus-4-6-fast":
		return "claude-opus-4-6[1m]-fast", true
	case "sonnet":
		return "claude-sonnet-5", true
	}
	return "", false
}

// migratePlanDefaultExecutionMode: Plan is opt-in per session, so a saved
// "always plan" default becomes Build.
func migratePlanDefaultExecutionMode(p *AppPreferences) bool {
	if p.DefaultExecutionMode == "plan" {
		p.DefaultExecutionMode = "build"
		return true
	}
	return false
}

// migrateLegacyDefaults upgrades old Opus defaults on the Opus-default
// prompts to the current default model.
func (m *MagicPromptModels) migrateLegacyDefaults() bool {
	newOpus := Default().SelectedModel
	changed := false
	for _, field := range []*string{
		&m.InvestigateIssueModel, &m.InvestigatePRModel, &m.InvestigateWorkflowRunModel,
		&m.CodeReviewModel, &m.FinalReviewModel, &m.ContextSummaryModel, &m.ResolveConflictsModel,
		&m.InvestigateSecurityAlertModel, &m.InvestigateAdvisoryModel, &m.InvestigateLinearIssueModel,
		&m.InvestigateSentryIssueModel, &m.InvestigateOrbitTaskModel, &m.ReviewCommentsModel,
	} {
		if *field == "opus" || *field == "claude-opus-4-7[1m]" {
			*field = newOpus
			changed = true
		}
	}
	return changed
}

// migrateDefaults clears stored prompts that equal a built-in default (current
// or legacy), so users who never customized a prompt get new defaults.
func (m *MagicPrompts) migrateDefaults() bool {
	changed := false
	for _, e := range []struct {
		def   string
		field **string
	}{
		{DefaultInvestigateIssuePrompt, &m.InvestigateIssue},
		{DefaultInvestigatePRPrompt, &m.InvestigatePR},
		{DefaultPRContentPrompt, &m.PRContent},
		{DefaultCommitMessagePrompt, &m.CommitMessage},
		{DefaultCodeReviewPrompt, &m.CodeReview},
		{DefaultContextSummaryPrompt, &m.ContextSummary},
		{DefaultResolveConflictsPrompt, &m.ResolveConflicts},
		{DefaultInvestigateWorkflowRunPrompt, &m.InvestigateWorkflowRun},
		{DefaultReleaseNotesPrompt, &m.ReleaseNotes},
		{DefaultSessionNamingPrompt, &m.SessionNaming},
		{DefaultParallelExecutionPrompt(), &m.ParallelExecution},
		{DefaultGlobalSystemPrompt, &m.GlobalSystemPrompt},
		{DefaultServerSystemPrompt, &m.ServerSystemPrompt},
		{DefaultProviderSwitchHandoffPrompt, &m.ProviderSwitchHandoff},
		{DefaultInvestigateSecurityAlertPrompt, &m.InvestigateSecurityAlert},
		{DefaultInvestigateAdvisoryPrompt, &m.InvestigateAdvisory},
		{DefaultInvestigateLinearIssuePrompt, &m.InvestigateLinearIssue},
		{DefaultInvestigateSentryIssuePrompt, &m.InvestigateSentryIssue},
		{DefaultInvestigateOrbitTaskPrompt, &m.InvestigateOrbitTask},
		{DefaultReviewCommentsPrompt, &m.ReviewComments},
	} {
		if *e.field != nil && **e.field == e.def {
			*e.field = nil
			changed = true
		}
	}
	if m.CommitMessage != nil {
		for _, legacy := range []string{legacyCommitMessagePrompt0, legacyCommitMessagePrompt1, legacyCommitMessagePrompt2} {
			if *m.CommitMessage == legacy {
				m.CommitMessage = nil
				changed = true
				break
			}
		}
	}
	if m.GlobalSystemPrompt != nil && isLegacyDefaultGlobalSystemPrompt(*m.GlobalSystemPrompt) {
		m.GlobalSystemPrompt = nil
		changed = true
	}
	if m.ParallelExecution != nil && strings.TrimSpace(*m.ParallelExecution) == strings.TrimSpace(legacyParallelExecutionPrompt) {
		m.ParallelExecution = nil
		changed = true
	}
	return changed
}

// --- Model id families ---

func isOpencodeModel(m string) bool    { return strings.HasPrefix(m, "opencode/") }
func isCursorModel(m string) bool      { return strings.HasPrefix(m, "cursor/") }
func isPiModel(m string) bool          { return strings.HasPrefix(m, "pi/") }
func isGrokModel(m string) bool        { return strings.HasPrefix(m, "grok/") }
func isKimiModel(m string) bool        { return strings.HasPrefix(m, "kimi/") }
func isDevinModel(m string) bool       { return strings.HasPrefix(m, "devin/") }
func isAntigravityModel(m string) bool { return strings.HasPrefix(m, "antigravity/") }
func isMuseModel(m string) bool        { return strings.HasPrefix(m, "muse/") }
func isKiroModel(m string) bool        { return strings.HasPrefix(m, "kiro/") }
func isCommandcodeModel(m string) bool { return strings.HasPrefix(m, "commandcode/") }
func isCopilotModel(m string) bool     { return strings.HasPrefix(m, "copilot/") }

func isCodexModel(m string) bool {
	return !isOpencodeModel(m) && !isCursorModel(m) && !isPiModel(m) && !isGrokModel(m) &&
		!isKimiModel(m) && !isDevinModel(m) && !isKiroModel(m) && !isCopilotModel(m) &&
		(strings.Contains(m, "codex") || strings.HasPrefix(m, "gpt-"))
}

func magicPromptModelMatchesBackend(model, backend string) bool {
	switch backend {
	case "codex":
		return isCodexModel(model)
	case "opencode":
		return isOpencodeModel(model)
	case "cursor":
		return isCursorModel(model)
	case "pi":
		return isPiModel(model)
	case "commandcode":
		return isCommandcodeModel(model)
	case "grok":
		return isGrokModel(model)
	case "kimi":
		return isKimiModel(model)
	case "devin":
		return isDevinModel(model)
	case "antigravity":
		return isAntigravityModel(model)
	case "muse":
		return isMuseModel(model)
	case "kiro":
		return isKiroModel(model)
	case "copilot":
		return isCopilotModel(model)
	case "claude":
		return !isCodexModel(model) && !isOpencodeModel(model) && !isCursorModel(model) &&
			!isPiModel(model) && !isGrokModel(model) && !isKimiModel(model) && !isDevinModel(model) &&
			!isAntigravityModel(model) && !isMuseModel(model) && !isKiroModel(model) && !isCommandcodeModel(model) && !isCopilotModel(model)
	}
	return true
}

func selectedModelForBackend(p *AppPreferences, backend string) string {
	switch backend {
	case "codex":
		return p.SelectedCodexModel
	case "opencode":
		return p.SelectedOpencodeModel
	case "cursor":
		return p.SelectedCursorModel
	case "pi":
		return p.SelectedPiModel
	case "commandcode":
		return p.SelectedCommandcodeModel
	case "grok":
		return p.SelectedGrokModel
	case "kimi":
		return p.SelectedKimiModel
	case "devin":
		return p.SelectedDevinModel
	case "antigravity":
		return p.SelectedAntigravityModel
	case "muse":
		return p.SelectedMuseModel
	case "kiro":
		return p.SelectedKiroModel
	case "copilot":
		return p.SelectedCopilotModel
	}
	return p.SelectedModel
}

// migrateFinalReviewPreferences gives the final review a model of its backend
// when the stored file has none or one of another backend.
func migrateFinalReviewPreferences(p *AppPreferences, raw map[string]json.RawMessage) bool {
	models, _ := asObject(raw["magic_prompt_models"])
	_, hasModel := models["final_review_model"]
	backend := p.DefaultBackend
	if p.MagicPromptBackends.FinalReviewBackend != nil {
		backend = *p.MagicPromptBackends.FinalReviewBackend
	}
	if hasModel && magicPromptModelMatchesBackend(p.MagicPromptModels.FinalReviewModel, backend) {
		return false
	}
	p.MagicPromptModels.FinalReviewModel = selectedModelForBackend(p, backend)
	return true
}

// --- Browser default host ---

// normalizeBrowserDefaultHost returns the canonical browser preview host, or
// nil when unset. Loopback names stay loopback; other hostnames are lowercased.
func normalizeBrowserDefaultHost(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*value)
	if trimmed == "" {
		return nil, nil
	}
	if len(trimmed) > 253 {
		return nil, errors.New("Browser default hostname is too long")
	}
	if strings.Contains(trimmed, "://") || strings.ContainsAny(trimmed, `/\@?#`) ||
		strings.IndexFunc(trimmed, unicode.IsSpace) >= 0 {
		return nil, errors.New("Enter a hostname or IP address, without a scheme, port, or path")
	}
	unbracketed := trimmed
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && len(trimmed) >= 2 {
		unbracketed = trimmed[1 : len(trimmed)-1]
	}
	if unbracketed == "" {
		return nil, errors.New("Enter a hostname or IP address")
	}
	if strings.Contains(unbracketed, ":") {
		ip, err := netip.ParseAddr(unbracketed)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return nil, errors.New("Enter a hostname or IP address, without a port")
		}
		s := ip.String()
		return &s, nil
	}
	if ip, err := netip.ParseAddr(unbracketed); err == nil && ip.Is4() {
		s := ip.String()
		return &s, nil
	}
	if !isBrowserHostname(unbracketed) {
		return nil, errors.New("Enter a hostname or IP address")
	}
	s := strings.ToLower(unbracketed)
	return &s, nil
}

func isBrowserHostname(host string) bool {
	if len(host) > 253 || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || !isASCIIAlnum(label[0]) || !isASCIIAlnum(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			if !isASCIIAlnum(label[i]) && label[i] != '-' {
				return false
			}
		}
	}
	return true
}

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
