package chat

import (
	"github.com/coollabsio/jean/internal/core"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/preferences"
)

// Rust: the prompt tests of chat/commands.rs, chat/mod.rs,
// chat/context_instructions.rs, chat/claude.rs and lib.rs.

// legacyParallelPrompt is lib.rs
// legacy_parallel_execution_prompt_before_subagent_strategy.
const legacyParallelPrompt = "In plan mode, structure plans so subagents can work simultaneously. In build/execute mode, use subagents in parallel for faster implementation.\n\nWhen launching multiple Task subagents, prefer sending them in a single message rather than sequentially. Group independent work items (e.g., editing separate files, researching unrelated questions) into parallel Task calls. Only sequence Tasks when one depends on another's output.\n\nInstruct each sub-agent to briefly outline its approach before implementing, so it can course-correct early without formal plan mode overhead.\n\nWhen specifying subagent_type for Task tool calls, always use the fully qualified name exactly as listed in the system prompt (e.g., \"code-simplifier:code-simplifier\", not just \"code-simplifier\"). If the agent type contains a colon, include the full namespace:name string."

func assertContains(t *testing.T, label, s string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(s, want) {
			t.Errorf("%s: missing %q", label, want)
		}
	}
}

func assertNotContains(t *testing.T, label, s string, unwanted ...string) {
	t.Helper()
	for _, u := range unwanted {
		if strings.Contains(s, u) {
			t.Errorf("%s: unexpectedly contains %q", label, u)
		}
	}
}

// --- chat/commands.rs ---

func TestCodexDefaultPromptInjectsPlanRulesOnlyInPlanMode(t *testing.T) {
	plan := codexDefaultGlobalSystemPrompt("plan")
	assertContains(t, "plan", plan,
		"## Plan Mode", "PLAN MODE", "<proposed_plan>", "approval UI",
		"Do not use the `update_plan` checklist tool", "Do not edit or write files",
		"Plan quality", "zero-context", "Plan created and ready for approval", "full revised plan")
	assertNotContains(t, "plan", plan, "## Not Plan Mode")

	build := codexDefaultGlobalSystemPrompt("build")
	assertNotContains(t, "build", build, "## Plan Mode", "<proposed_plan>", "CodexPlan")
	assertContains(t, "build", build, "## Not Plan Mode")
	// Shared rules come once, from the global default prompt.
	resolved := resolveCodexGlobalSystemPrompt(nil, "build")
	assertContains(t, "resolved build", resolved, "## Not Plan Mode")
	if n := strings.Count(resolved, "Jean Worktree Policy"); n != 1 {
		t.Errorf("Jean Worktree Policy appears %d times, want 1", n)
	}
	if n := strings.Count(resolved, "Keep Code Simple"); n != 1 {
		t.Errorf("Keep Code Simple appears %d times, want 1", n)
	}

	yolo := codexDefaultGlobalSystemPrompt("yolo")
	assertNotContains(t, "yolo", yolo, "## Plan Mode", "<proposed_plan>", "CodexPlan")
	assertContains(t, "yolo", yolo, "## Not Plan Mode")
}

func TestDefaultGlobalPromptIsUsedWhenPreferenceIsMissingOrEmpty(t *testing.T) {
	if got := effectiveGlobalSystemPrompt(nil); got != preferences.DefaultGlobalSystemPrompt {
		t.Errorf("nil preference: got %q", got)
	}
	if got := effectiveGlobalSystemPrompt(core.Ptr("  ")); got != preferences.DefaultGlobalSystemPrompt {
		t.Errorf("blank preference: got %q", got)
	}
}

func TestConfiguredGlobalPromptIsPreserved(t *testing.T) {
	if got := effectiveGlobalSystemPrompt(core.Ptr("  Custom global rule.  ")); got != "Custom global rule." {
		t.Errorf("got %q", got)
	}
}

func TestCodexDefaultPromptHasRunEnvironmentRulesOnceInEveryMode(t *testing.T) {
	for _, mode := range []string{"plan", "build", "yolo"} {
		prompt := resolveCodexGlobalSystemPrompt(nil, mode)
		if n := strings.Count(prompt, "## Jean Run Environment"); n != 1 {
			t.Errorf("%s: ## Jean Run Environment appears %d times, want 1", mode, n)
		}
		assertContains(t, mode, prompt, "start_run_environment")
	}
}

func TestCodexLegacyGlobalDefaultResolvesToModeSpecificPrompt(t *testing.T) {
	legacyDefault := "### 1. Plan Mode Default\n" +
		"- Every Codex plan-mode response that contains or revises a plan must use `update_plan`/`CodexPlan`; do not provide plain-text-only plans.\n" +
		"\n" +
		"## Jean Worktree Policy"

	yolo := resolveCodexGlobalSystemPrompt(&legacyDefault, "yolo")
	assertContains(t, "yolo", yolo, "### 3. Self-Improvement Loop", "## Not Plan Mode")
	assertNotContains(t, "yolo", yolo, "Plan Mode Default")

	plan := resolveCodexGlobalSystemPrompt(&legacyDefault, "plan")
	assertContains(t, "plan", plan, "### 3. Self-Improvement Loop", "## Plan Mode", "<proposed_plan>")
}

func TestCodexCustomGlobalPromptIsPreserved(t *testing.T) {
	custom := "Custom project rule: always mention the release train."
	if got := resolveCodexGlobalSystemPrompt(&custom, "yolo"); got != custom {
		t.Errorf("got %q", got)
	}
}

// Rust builds parts by hand and calls append_codex_execution_mode_instruction;
// in Go that step lives inside the Codex assembly, so the test drives it.
func TestCodexExecutionModeInstructionIsLastAuthoritativePart(t *testing.T) {
	rt := newTestRuntime(t)
	writePreferences(t, rt.DataDir, "Custom prompt still says Every Codex plan-mode response must use STALE_PLAN_MARKER.")

	combined := assembleSystemPrompt(rt, promptRequest{
		SessionID: "s-codex-last", WorktreeID: "wt-1", Backend: model.BackendCodex,
		ExecutionMode: "yolo", IncludeRecap: true,
	})

	stale := strings.LastIndex(combined, "STALE_PLAN_MARKER")
	override := strings.LastIndex(combined, "FULL ACCESS MODE")
	if stale < 0 || override < 0 {
		t.Fatalf("stale=%d override=%d in:\n%s", stale, override, combined)
	}
	if override < stale {
		t.Error("the current execution-mode override must come after stale plan instructions")
	}
	instructions := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(combined), "---"))
	if !strings.HasSuffix(instructions, "switching back to plan mode.") {
		t.Errorf("instructions do not end with the mode override:\n%s", instructions)
	}
}

func TestCodexExecutionModeInstructionOverridesBuildAndYolo(t *testing.T) {
	if got := codexExecutionModeInstruction("plan"); got != "" {
		t.Errorf("plan: got %q, want none", got)
	}

	build := codexExecutionModeInstruction("build")
	assertContains(t, "build", build,
		"BUILD MODE", "Start implementing immediately", "Do NOT emit <proposed_plan>",
		"supersedes any earlier plan-mode", "approved plan")

	yolo := codexExecutionModeInstruction("yolo")
	assertContains(t, "yolo", yolo,
		"FULL ACCESS MODE", "Start implementing immediately", "Do NOT emit <proposed_plan>",
		"Do not ask for confirmation", "supersedes any earlier plan-mode", "approved plan")
}

// --- chat/claude.rs ---

// Each output rule has one owner (the recap) and the default instructions
// stay inside a size budget.
func TestDefaultInstructionsHaveNoDuplicateRulesAndFitBudget(t *testing.T) {
	for _, mode := range []string{"build", "yolo"} {
		var parts []string
		appendSubagentPolicyBeforeGlobal(&parts, core.Ptr(preferences.DefaultParallelExecutionPrompt()), preferences.DefaultGlobalSystemPrompt)
		instruction := claudeExecutionModeInstruction(mode)
		if instruction == "" {
			t.Fatalf("%s: no Claude mode instruction", mode)
		}
		parts = append(parts, instruction, recapInstruction)
		prompt := strings.Join(parts, "\n")

		for _, phrase := range []string{"Reply with a number:", "Markdown table", "Keep Code Simple", "project-wide learning", "Keep links"} {
			if n := strings.Count(prompt, phrase); n != 1 {
				t.Errorf("%s: %q appears %d times, want 1", mode, phrase, n)
			}
		}
		assertNotContains(t, mode, prompt, "how to test the changes", "Not tested in browser", "Clickable")
		if len(prompt) >= 14_000 {
			t.Errorf("%s: %d chars, want < 14000", mode, len(prompt))
		}
	}
}

func TestClaudeExecutionModeInstructionPerMode(t *testing.T) {
	for _, mode := range []string{"", "build", "auto", "supervised"} {
		got := claudeExecutionModeInstruction(mode)
		assertContains(t, "mode "+mode, got, "You are in BUILD MODE.", "Do NOT use EnterPlanMode or ExitPlanMode.")
	}
	yolo := claudeExecutionModeInstruction("yolo")
	assertContains(t, "yolo", yolo, "You are in FULL ACCESS MODE.", "Do not ask for confirmation before routine implementation steps.")
	if got := claudeExecutionModeInstruction("plan"); got != "" {
		t.Errorf("plan: got %q, want none", got)
	}
}

// --- chat/mod.rs ---

func TestRecapHowToTestRuleRequestsManualSmokeTestWhenUseful(t *testing.T) {
	assertContains(t, "recap", recapInstruction, "smoke test", "manual", "if it makes sense")
}

func TestRecapHoldsInlineQuestion(t *testing.T) {
	assertContains(t, "recap", recapInstruction,
		"put the question at the end of the recap", "`Reply with a number:`",
		"Ask each question exactly once", "repeat this block per question")
}

func TestRecapFindingsTableListsEveryItem(t *testing.T) {
	assertContains(t, "recap", recapInstruction,
		"The table must include EVERY item from the turn", "do not drop items to make the recap shorter")
}

func TestRecapShowsScreenshotsAsGalleryBlock(t *testing.T) {
	assertContains(t, "recap", recapInstruction, "fenced code block with the language `screenshots`")
}

func TestRecapRequestsLocalDevEnvTestedLine(t *testing.T) {
	assertContains(t, "recap", recapInstruction, "Tested against local dev env: Yes", "Tested against local dev env: No")
}

func TestDisabledSubagentPromptingForbidsUnrequestedTaskCalls(t *testing.T) {
	policy := subagentPolicyText(nil)
	assertContains(t, "policy", policy, "Do NOT spawn sub-agents", "unless the user explicitly asks")
	if got := subagentPolicyText(core.Ptr("  ")); got != policy {
		t.Errorf("blank prompt: got %q, want the off policy", got)
	}
	if policy != noSubagentInstruction {
		t.Errorf("policy = %q, want NO_SUBAGENT_INSTRUCTION", policy)
	}
}

func TestEnabledSubagentPromptingUsesTheParallelPromptVerbatim(t *testing.T) {
	prompt := "Use two Task agents for this research."
	if got := subagentPolicyText(&prompt); got != prompt {
		t.Errorf("got %q", got)
	}
	if got := subagentPolicyText(core.Ptr("  Use two Task agents.  ")); got != "Use two Task agents." {
		t.Errorf("got %q", got)
	}
}

func TestSubagentPolicyIsEmittedBeforeACustomGlobalPrompt(t *testing.T) {
	off := []string{"Respond to the user in French."}
	appendSubagentPolicyBeforeGlobal(&off, nil, "Custom rule: do spawn a Task agent for research.")
	offText := strings.Join(off, "\n\n")
	policy := strings.Index(offText, "Do NOT spawn sub-agents")
	custom := strings.Index(offText, "Custom rule: do spawn a Task agent")
	if policy < 0 || custom < 0 || policy > custom {
		t.Errorf("policy at %d, custom at %d:\n%s", policy, custom, offText)
	}

	var on []string
	appendSubagentPolicyBeforeGlobal(&on, core.Ptr("Fan out with Task agents."), "Custom global prompt.")
	if len(on) != 2 || on[0] != "Fan out with Task agents." || on[1] != "Custom global prompt." {
		t.Errorf("on = %q", on)
	}
}

// --- chat/context_instructions.rs ---

func TestFormatLoadedContextInlinesEachContextFile(t *testing.T) {
	dir := t.TempDir()
	advisory := filepath.Join(dir, "advisory.md")
	saved := filepath.Join(dir, "saved.md")
	mustWrite(t, advisory, "# Advisory\n\nPrivate vulnerability details")
	mustWrite(t, saved, "# Saved context\n\nPrior investigation")

	content := formatLoadedContext([]string{advisory, saved})

	if !strings.HasPrefix(content, "# Loaded Context\n\n") {
		t.Errorf("content does not start with the header:\n%s", content)
	}
	assertContains(t, "content", content, "Private vulnerability details", "Prior investigation")
}

// --- lib.rs ---

func TestClearedParallelPromptIsOffAndNullUsesTheDefault(t *testing.T) {
	if got := resolveStoredParallelExecutionPrompt(nil); got == nil || !strings.Contains(*got, "Subagent Strategy") {
		t.Errorf("nil: got %v, want the default", got)
	}
	for _, cleared := range []string{"", "  \n"} {
		if got := resolveStoredParallelExecutionPrompt(&cleared); got != nil {
			t.Errorf("%q: got %q, want off", cleared, *got)
		}
	}
	if got := resolveStoredParallelExecutionPrompt(core.Ptr("Custom parallel rule.")); got == nil || *got != "Custom parallel rule." {
		t.Errorf("custom: got %v", got)
	}
	legacy := legacyParallelPrompt
	if got := resolveStoredParallelExecutionPrompt(&legacy); got == nil || *got != preferences.DefaultParallelExecutionPrompt() {
		t.Errorf("legacy stored prompt: got %v, want the current default", deref(got))
	}
	if got := upgradeLegacyParallelExecutionPrompt(nil); got != nil {
		t.Errorf("upgrade(nil) = %q, want nil", *got)
	}
	if got := upgradeLegacyParallelExecutionPrompt(core.Ptr("leave this")); got == nil || *got != "leave this" {
		t.Errorf("upgrade(custom) = %v", got)
	}
}

// upgrade_legacy_parallel_execution_prompt's other branch (no Rust test).
func TestUpgradeLegacyParallelExecutionPromptReplacesTheLegacyDefault(t *testing.T) {
	legacy := "  " + legacyParallelPrompt + "\n"
	got := upgradeLegacyParallelExecutionPrompt(&legacy)
	if got == nil || *got != preferences.DefaultParallelExecutionPrompt() {
		t.Errorf("got %v, want the current default", deref(got))
	}
}

// --- assembly order ---

func writePreferences(t *testing.T, dataDir, globalPrompt string) {
	t.Helper()
	mustWrite(t, filepath.Join(dataDir, "preferences.json"),
		`{"magic_prompts":{"global_system_prompt":`+jsonString(globalPrompt)+`}}`)
}

func jsonString(s string) string {
	data, err := model.MarshalCompact(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assertOrder checks that each marker occurs, in the given order.
func assertOrder(t *testing.T, label, s string, markers ...string) {
	t.Helper()
	last := -1
	for _, marker := range markers {
		i := strings.Index(s, marker)
		if i < 0 {
			t.Errorf("%s: missing %q", label, marker)
			return
		}
		if i < last {
			t.Errorf("%s: %q comes before the previous marker", label, marker)
		}
		last = i
	}
}

const (
	testGlobalPrompt   = "Custom global rule for ordering."
	testParallelPrompt = "Fan out with Task agents."
	testSavedContext   = "Saved investigation notes."
)

func TestAssembleSystemPromptClaudeOrdering(t *testing.T) {
	rt := newTestRuntime(t)
	writePreferences(t, rt.DataDir, testGlobalPrompt)
	mustWrite(t, filepath.Join(rt.DataDir, "session-context", "s-claude-context-x.md"), testSavedContext)
	req := promptRequest{
		SessionID: "s-claude", WorktreeID: "wt-1", Backend: model.BackendClaude,
		ExecutionMode: "build", AILanguage: "French", ParallelPrompt: core.Ptr(testParallelPrompt), IncludeRecap: true,
	}

	got := assembleSystemPrompt(rt, req)

	if !strings.HasPrefix(got, "# Instructions\n\nRespond to the user in French.\n") {
		t.Errorf("prompt does not start with the language:\n%s", got)
	}
	assertOrder(t, "claude", got,
		"Respond to the user in French.",
		testParallelPrompt,
		testGlobalPrompt,
		"You are in BUILD MODE.",
		"## End-of-turn recap",
		"# Loaded Context",
		"- 1 Saved Context(s)",
		testSavedContext,
	)

	req.IncludeRecap = false
	req.ParallelPrompt = nil
	got = assembleSystemPrompt(rt, req)
	assertNotContains(t, "claude without recap", got, "## End-of-turn recap")
	assertOrder(t, "claude fan-out off", got, "Do NOT spawn sub-agents", testGlobalPrompt, "You are in BUILD MODE.", testSavedContext)

	req.ExecutionMode = "plan"
	got = assembleSystemPrompt(rt, req)
	assertNotContains(t, "claude plan", got, "You are in BUILD MODE.", "You are in FULL ACCESS MODE.")
}

func TestAssembleSystemPromptCodexOrdering(t *testing.T) {
	rt := newTestRuntime(t)
	writePreferences(t, rt.DataDir, testGlobalPrompt)
	mustWrite(t, filepath.Join(rt.DataDir, "session-context", "s-codex-context-x.md"), testSavedContext)
	req := promptRequest{
		SessionID: "s-codex", WorktreeID: "wt-1", Backend: model.BackendCodex,
		ExecutionMode: "yolo", AILanguage: "French", ParallelPrompt: core.Ptr(testParallelPrompt), IncludeRecap: true,
	}

	got := assembleSystemPrompt(rt, req)

	if !strings.HasPrefix(got, "# Instructions\n\nRespond to the user in French.\n") {
		t.Errorf("prompt does not start with the language:\n%s", got)
	}
	assertOrder(t, "codex", got,
		"Respond to the user in French.",
		testParallelPrompt,
		testGlobalPrompt,
		"## End-of-turn recap",
		"You are in FULL ACCESS MODE.",
		"# Loaded Context",
		testSavedContext,
	)
	// The mode instruction is the last instruction part.
	instructions, _, _ := strings.Cut(got, "\n---\n\n")
	if !strings.HasSuffix(strings.TrimSpace(instructions), codexYoloModeInstruction) {
		t.Errorf("mode instruction is not the last part:\n%s", instructions)
	}
	// Codex reads the same text from the combined file.
	file, err := os.ReadFile(filepath.Join(rt.DataDir, "combined-contexts", "s-codex-codex-combined.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(file) != got {
		t.Error("combined file differs from the returned prompt")
	}

	req.IncludeRecap = false
	got = assembleSystemPrompt(rt, req)
	assertNotContains(t, "codex without recap", got, "## End-of-turn recap")
	assertContains(t, "codex without recap", got, "You are in FULL ACCESS MODE.", testSavedContext)
}
