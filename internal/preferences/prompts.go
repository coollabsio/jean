package preferences

import "strings"

// DefaultParallelExecutionPrompt is the built-in parallel-execution magic prompt.
func DefaultParallelExecutionPrompt() string {
	return defaultParallelExecutionPrompt
}

// IsLegacyParallelExecutionPrompt is true only for a previous built-in
// parallel-execution prompt.
func IsLegacyParallelExecutionPrompt(prompt string) bool {
	prompt = strings.TrimSpace(prompt)
	return prompt == legacyParallelExecutionPrompt ||
		prompt == legacyParallelExecutionSection+"\n\n"+legacyParallelExecutionPrompt
}

// withoutSection removes the section that starts with start, up to the next
// blank line. The inputs are built-in prompts, so a missing section is a bug.
func withoutSection(prompt, start string) string {
	begin := strings.Index(prompt, start)
	if begin < 0 {
		panic("preferences: default prompt has no section " + start)
	}
	end := strings.Index(prompt[begin:], "\n\n")
	if end < 0 {
		panic("preferences: section does not end with a blank line")
	}
	end += begin + 2
	return prompt[:begin] + prompt[end:]
}

// The previous built-in global prompts, each before one section was added.
func globalPromptWithoutSecurity() string {
	return withoutSection(previousDefaultGlobalSystemPrompt, securitySectionStart)
}

func globalPromptWithoutSimilarIssuesRule() string {
	return strings.Replace(DefaultGlobalSystemPrompt, similarIssuesRuleLine, "", 1)
}

func globalPromptWithoutLinks() string {
	return withoutSection(globalPromptWithoutSimilarIssuesRule(), linksSectionStart)
}

func globalPromptWithoutSecrets() string {
	return withoutSection(globalPromptWithoutSecurity(), secretsSectionStart)
}

func globalPromptWithLegacyUIVerification() string {
	prompt := globalPromptWithoutSecrets()
	start := strings.Index(prompt, uiVerificationRulesStart)
	end := strings.Index(prompt, uiVerificationRulesEnd)
	if start < 0 || end < 0 {
		panic("preferences: default prompt has no UI verification rules")
	}
	return prompt[:start] + legacyUIVerificationRules + prompt[end+len(uiVerificationRulesEnd):]
}

func globalPromptWithoutBranchRule() string {
	return strings.Replace(globalPromptWithLegacyUIVerification(), branchRuleLine, "", 1)
}

// isLegacyDefaultGlobalSystemPrompt is true only for a previous built-in
// global prompt. Any other text, including a customized prompt, is kept.
func isLegacyDefaultGlobalSystemPrompt(prompt string) bool {
	normalized := strings.ReplaceAll(prompt, "\r\n", "\n")
	trimmed := strings.TrimSpace(normalized)
	for _, legacy := range []string{
		previousDefaultGlobalSystemPrompt,
		globalPromptWithoutSecurity(),
		globalPromptWithoutSecrets(),
		globalPromptWithLegacyUIVerification(),
		globalPromptWithoutLinks(),
		globalPromptWithoutSimilarIssuesRule(),
	} {
		if trimmed == strings.TrimSpace(legacy) {
			return true
		}
	}
	start := strings.Index(normalized, legacySubagentStrategySection)
	if start < 0 {
		return false
	}
	rest := normalized[start+len(legacySubagentStrategySection):]
	if strings.Contains(rest, "### 3. Subagent Strategy to keep main context window clean") {
		return false
	}
	renumbered := normalized[:start] + rest
	for _, r := range [][2]string{
		{"### 7. Autonomous Bug Fixing", "### 6. Autonomous Bug Fixing"},
		{"### 6. Demand Elegance (Balanced)", "### 5. Demand Elegance (Balanced)"},
		{"### 5. Verification Before Done", "### 4. Verification Before Done"},
		{"### 4. Self-Improvement Loop", "### 3. Self-Improvement Loop"},
	} {
		renumbered = strings.ReplaceAll(renumbered, r[0], r[1])
	}
	return strings.TrimSpace(renumbered) == strings.TrimSpace(globalPromptWithoutBranchRule())
}
