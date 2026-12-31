package preferences

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Test doubles for the hooks other modules own. Registered once; each test
// sets the behavior it needs.
var (
	systemCodexFound atomic.Bool
	beforeSaveTest   func(old, next *AppPreferences) error
)

func init() {
	RegisterCLISourceDetector("codex_cli_source", func(*core.Runtime) bool { return systemCodexFound.Load() })
	OnBeforeSave(func(_ context.Context, _ *core.Runtime, old, next *AppPreferences) error {
		if beforeSaveTest != nil {
			return beforeSaveTest(old, next)
		}
		return nil
	})
}

func newRuntime(t *testing.T) *core.Runtime {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	rt, err := core.NewRuntime(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatal(err)
	}
	return rt
}

func dispatch(t *testing.T, rt *core.Runtime, name string, args any) ([]byte, error) {
	t.Helper()
	var raw json.RawMessage
	if args != nil {
		var err error
		if raw, err = json.Marshal(args); err != nil {
			t.Fatal(err)
		}
	}
	return core.Dispatch(context.Background(), rt, name, raw)
}

func mustDispatch(t *testing.T, rt *core.Runtime, name string, args any) []byte {
	t.Helper()
	out, err := dispatch(t, rt, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out
}

func wantError(t *testing.T, rt *core.Runtime, name string, args any, want string) {
	t.Helper()
	_, err := dispatch(t, rt, name, args)
	if err == nil || err.Error() != want {
		t.Fatalf("%s error = %v, want %q", name, err, want)
	}
}

// recordEvents returns a function that lists the cache keys invalidated so far.
func recordEvents(t *testing.T, rt *core.Runtime) func() [][]string {
	var mu sync.Mutex
	var got [][]string
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event != "cache:invalidate" {
			return
		}
		var p struct{ Keys []string }
		_ = json.Unmarshal(payload, &p)
		mu.Lock()
		got = append(got, p.Keys)
		mu.Unlock()
	})
	t.Cleanup(unsubscribe)
	return func() [][]string {
		mu.Lock()
		defer mu.Unlock()
		return append([][]string(nil), got...)
	}
}

func writePrefsFile(t *testing.T, rt *core.Runtime, content any) string {
	t.Helper()
	data, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(rt.DataDir, "preferences.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadPrefs(t *testing.T, rt *core.Runtime) AppPreferences {
	t.Helper()
	var p AppPreferences
	mustDecode(t, mustDispatch(t, rt, "load_preferences", nil), &p)
	return p
}

func ptr[T any](v T) *T { return &v }

// --- load_preferences ---

func TestPartialPreferencesFileUsesDefaultsForMissingKeys(t *testing.T) {
	// Issue #979: a hand-written file with only some keys must load.
	rt := newRuntime(t)
	writePrefsFile(t, rt, map[string]any{"auto_update_ai_backends": false})
	p := loadPrefs(t, rt)
	if p.Theme != "dark" || p.ClaudeCLISource != "jean" || p.AutoUpdateAIBackends {
		t.Fatalf("theme=%q claude_cli_source=%q auto_update=%v", p.Theme, p.ClaudeCLISource, p.AutoUpdateAIBackends)
	}
}

func TestMissingKeysTakeTheirDocumentedDefaults(t *testing.T) {
	full, _ := json.Marshal(Default())
	for key, check := range map[string]func(AppPreferences) bool{
		"web_access_sounds_enabled":          func(p AppPreferences) bool { return p.WebAccessSoundsEnabled },
		"default_codex_model_verbosity":      func(p AppPreferences) bool { return p.DefaultCodexModelVerbosity == "medium" },
		"mobile_zoom_level":                  func(p AppPreferences) bool { return p.MobileZoomLevel == 100 },
		"sync_zoom_levels":                   func(p AppPreferences) bool { return p.SyncZoomLevels },
		"has_seen_jean_mcp_intro":            func(p AppPreferences) bool { return !p.HasSeenJeanMCPIntro },
		"has_seen_external_display_zoom_tip": func(p AppPreferences) bool { return !p.HasSeenExternalDisplayZoomTip },
		"show_full_file_path":                func(p AppPreferences) bool { return !p.ShowFullFilePath },
		"spellcheck_enabled":                 func(p AppPreferences) bool { return p.SpellcheckEnabled },
		"font_weight":                        func(p AppPreferences) bool { return p.FontWeight == "normal" },
		"codex_auto_steer_enabled":           func(p AppPreferences) bool { return p.CodexAutoSteerEnabled },
		"opencode_auto_steer_enabled":        func(p AppPreferences) bool { return p.OpencodeAutoSteerEnabled },
		"pi_auto_steer_enabled":              func(p AppPreferences) bool { return p.PiAutoSteerEnabled },
		"claude_auto_steer_enabled":          func(p AppPreferences) bool { return p.ClaudeAutoSteerEnabled },
		"grok_auto_steer_enabled":            func(p AppPreferences) bool { return p.GrokAutoSteerEnabled },
		"finished_session_animation_enabled": func(p AppPreferences) bool { return p.FinishedSessionAnimationEnabled },
		"jean_mcp_enabled":                   func(p AppPreferences) bool { return p.JeanMCPEnabled },
		"agent_browser_enabled":              func(p AppPreferences) bool { return p.AgentBrowserEnabled },
		"browser_default_host":               func(p AppPreferences) bool { return p.BrowserDefaultHost == nil },
	} {
		var obj map[string]json.RawMessage
		_ = json.Unmarshal(full, &obj)
		delete(obj, key)
		data, _ := json.Marshal(obj)
		var p AppPreferences
		if err := json.Unmarshal(data, &p); err != nil || !check(p) {
			t.Errorf("missing %s: err=%v, default not applied", key, err)
		}
	}
}

func TestOpinionatedAutoUpdateKeepsSavedSelection(t *testing.T) {
	var p AppPreferences
	mustDecode(t, []byte(`{"opinionated_auto_update":["rtk"]}`), &p)
	if len(p.OpinionatedAutoUpdate) != 1 || p.OpinionatedAutoUpdate[0] != "rtk" {
		t.Fatalf("saved selection changed: %v", p.OpinionatedAutoUpdate)
	}
	mustDecode(t, []byte(`{"opinionated_auto_update":[]}`), &p)
	if len(p.OpinionatedAutoUpdate) != 0 {
		t.Fatal("auto-update was enabled after the user disabled all plugins")
	}
}

func TestSavedFalseIsKeptForDefaultTrueFields(t *testing.T) {
	var p AppPreferences
	mustDecode(t, []byte(`{"codex_auto_steer_enabled": false, "finished_session_animation_enabled": false, "agent_browser_enabled": false, "jean_mcp_enabled": false}`), &p)
	if p.CodexAutoSteerEnabled || p.FinishedSessionAnimationEnabled || p.AgentBrowserEnabled || p.JeanMCPEnabled {
		t.Fatal("explicit false was replaced by the default")
	}
}

func TestLoadForcesJeanMCPOnAndRewritesFile(t *testing.T) {
	rt := newRuntime(t)
	path := writePrefsFile(t, rt, map[string]any{"jean_mcp_enabled": false})
	if !loadPrefs(t, rt).JeanMCPEnabled {
		t.Fatal("jean_mcp_enabled stayed off")
	}
	var onDisk AppPreferences
	mustDecode(t, readFile(t, path), &onDisk)
	if !onDisk.JeanMCPEnabled {
		t.Fatal("migration was not saved")
	}
}

func TestLoadMigratesRetiredModelsAndModes(t *testing.T) {
	rt := newRuntime(t)
	writePrefsFile(t, rt, map[string]any{
		"selected_model":         "sonnet",
		"default_execution_mode": "plan",
		"branch_naming_model":    "haiku",
		"session_naming_model":   "haiku",
		"magic_prompt_models":    map[string]any{"code_review_model": "opus", "review_comments_model": "claude-opus-4-7[1m]", "pr_content_model": "haiku"},
	})
	p := loadPrefs(t, rt)
	def := Default().SelectedModel
	if p.SelectedModel != "claude-sonnet-5" || p.DefaultExecutionMode != "build" ||
		p.BranchNamingModel != "sonnet" || p.SessionNamingModel != "sonnet" ||
		p.MagicPromptModels.CodeReviewModel != def || p.MagicPromptModels.ReviewCommentsModel != def ||
		p.MagicPromptModels.PRContentModel != "haiku" {
		t.Fatalf("unexpected migration result: %+v", p)
	}
	for _, kept := range []string{"claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6"} {
		writePrefsFile(t, rt, map[string]any{"selected_model": kept})
		if got := loadPrefs(t, rt).SelectedModel; got != kept {
			t.Errorf("selected_model %q became %q", kept, got)
		}
	}
}

func TestLoadKeepsReviewCommentsOverridesAndFillsFinalReview(t *testing.T) {
	rt := newRuntime(t)
	writePrefsFile(t, rt, map[string]any{
		"magic_prompt_models":       map[string]any{"review_comments_model": "gpt-5.4"},
		"magic_prompt_providers":    map[string]any{"review_comments_provider": "foo"},
		"magic_prompt_backends":     map[string]any{"review_comments_backend": "codex"},
		"magic_prompt_efforts":      map[string]any{"review_comments_effort": "medium"},
		"magic_code_review_configs": []any{map[string]any{"backend": "codex", "model": "gpt-5.4", "reasoning_effort": "xhigh"}},
		"magic_prompt_modes":        map[string]any{"investigate_issue_mode": "yolo", "review_comments_mode": "plan"},
	})
	p := loadPrefs(t, rt)
	switch {
	case p.MagicPromptModels.ReviewCommentsModel != "gpt-5.4",
		*p.MagicPromptProviders.ReviewCommentsProvider != "foo",
		*p.MagicPromptBackends.ReviewCommentsBackend != "codex",
		*p.MagicPromptEfforts.ReviewCommentsEffort != "medium",
		*p.MagicCodeReviewConfigs[0].ReasoningEffort != "xhigh",
		p.MagicCodeReviewConfigs[0].FixMode != "plan",
		p.MagicPromptModes.InvestigateIssueMode != "yolo",
		p.MagicPromptModes.CodeReviewFixMode != "plan",
		p.MagicPromptModes.FinalReviewMode != "yolo",
		p.MagicPromptModels.FinalReviewModel != Default().SelectedModel:
		t.Fatalf("overrides not preserved: %+v", p)
	}
}

func TestFinalReviewModelFollowsItsBackend(t *testing.T) {
	rt := newRuntime(t)
	writePrefsFile(t, rt, map[string]any{
		"selected_codex_model":  "gpt-6.3-astra",
		"magic_prompt_models":   map[string]any{"final_review_model": "claude-opus-5-5"},
		"magic_prompt_backends": map[string]any{"final_review_backend": "codex"},
	})
	if got := loadPrefs(t, rt).MagicPromptModels.FinalReviewModel; got != "gpt-6.3-astra" {
		t.Fatalf("final_review_model = %q, want the codex model", got)
	}
}

func previousGlobalSystemPrompt() string {
	bumped := globalPromptWithoutBranchRule()
	for _, r := range [][2]string{
		{"### 6. Autonomous Bug Fixing", "### 7. Autonomous Bug Fixing"},
		{"### 5. Demand Elegance (Balanced)", "### 6. Demand Elegance (Balanced)"},
		{"### 4. Verification Before Done", "### 5. Verification Before Done"},
		{"### 3. Self-Improvement Loop", "### 4. Self-Improvement Loop"},
	} {
		bumped = strings.ReplaceAll(bumped, r[0], r[1])
	}
	return strings.Replace(bumped, "### 4. Self-Improvement Loop",
		"### 3. Subagent Strategy to keep main context window clean\n"+
			"- Offload research, exploration, and parallel analysis to subagents\n"+
			"- For complex problems, throw more compute at it via subagents\n"+
			"- One task per subagent for focused execution\n\n### 4. Self-Improvement Loop", 1)
}

func TestLegacyVariantShapes(t *testing.T) {
	if s := globalPromptWithoutSecurity(); strings.Contains(s, "## Security") ||
		!strings.Contains(s, "Avoid introducing bugs.\n\n## Commits and Pull Requests") {
		t.Error("without-security variant has the wrong shape")
	}
	if s := globalPromptWithoutLinks(); strings.Contains(s, "## Jean Links") ||
		!strings.Contains(s, "Keep all work on the current branch.\n\n## Jean Run Environment") {
		t.Error("without-links variant has the wrong shape")
	}
	if s := globalPromptWithoutSimilarIssuesRule(); s == DefaultGlobalSystemPrompt || !strings.Contains(s, "## Jean Links") {
		t.Error("without-similar-issues variant has the wrong shape")
	}
	if s := globalPromptWithoutSecrets(); strings.Contains(s, "Jean Secrets") ||
		!strings.Contains(s, "URL/port you used.\n\n## Important!") {
		t.Error("without-secrets variant has the wrong shape")
	}
	if s := globalPromptWithLegacyUIVerification(); !strings.Contains(s, "Verify UI changes in the running app instead.") ||
		strings.Contains(s, "Not tested in browser") {
		t.Error("legacy UI verification variant has the wrong shape")
	}
}

func TestLoadClearsStoredPromptsThatEqualABuiltInDefault(t *testing.T) {
	legacyGlobal := []string{
		DefaultGlobalSystemPrompt,
		previousDefaultGlobalSystemPrompt,
		globalPromptWithoutSecurity(),
		globalPromptWithoutLinks(),
		globalPromptWithoutSimilarIssuesRule(),
		globalPromptWithoutSecrets(),
		globalPromptWithLegacyUIVerification(),
		previousGlobalSystemPrompt(),
		strings.ReplaceAll(previousGlobalSystemPrompt(), "\n", "\r\n"),
	}
	legacyParallel := []string{
		legacyParallelExecutionPrompt,
		legacyParallelExecutionSection + "\n\n" + legacyParallelExecutionPrompt,
	}
	for i, prompt := range legacyGlobal {
		rt := newRuntime(t)
		writePrefsFile(t, rt, map[string]any{"magic_prompts": map[string]any{
			"global_system_prompt": prompt,
			"parallel_execution":   legacyParallel[i%len(legacyParallel)],
			"commit_message":       legacyCommitMessagePrompt1,
			"investigate_issue":    DefaultInvestigateIssuePrompt,
		}})
		m := loadPrefs(t, rt).MagicPrompts
		if m.GlobalSystemPrompt != nil || m.ParallelExecution != nil || m.CommitMessage != nil || m.InvestigateIssue != nil {
			t.Errorf("variant %d: built-in prompt kept as a customization", i)
		}
	}

	rt := newRuntime(t)
	custom := previousGlobalSystemPrompt() + "\n\nExtra user rule: keep my wording."
	writePrefsFile(t, rt, map[string]any{"magic_prompts": map[string]any{
		"global_system_prompt": custom,
		"parallel_execution":   "Custom parallel prompt.",
	}})
	m := loadPrefs(t, rt).MagicPrompts
	if m.GlobalSystemPrompt == nil || *m.GlobalSystemPrompt != custom || m.ParallelExecution == nil {
		t.Fatal("customized prompts were cleared")
	}
}

func TestCLISourceIsAutoSelectedOnlyBeforeTheUserSavedOne(t *testing.T) {
	systemCodexFound.Store(true)
	t.Cleanup(func() { systemCodexFound.Store(false) })

	rt := newRuntime(t)
	if got := loadPrefs(t, rt).CodexCLISource; got != "path" {
		t.Fatalf("no file: codex_cli_source = %q, want path", got)
	}
	if !platform.Exists(filepath.Join(rt.DataDir, "preferences.json")) {
		t.Fatal("auto-selection on a fresh install was not saved")
	}

	writePrefsFile(t, rt, map[string]any{"codex_cli_source": "jean"})
	if got := loadPrefs(t, rt).CodexCLISource; got != "jean" {
		t.Fatalf("saved jean was overridden: %q", got)
	}
	writePrefsFile(t, rt, map[string]any{"theme": "light"})
	if got := loadPrefs(t, rt).CodexCLISource; got != "path" {
		t.Fatalf("file without the key: codex_cli_source = %q, want path", got)
	}
}

func TestLoadMovesCLIProfileSettingsToTheirOwnFile(t *testing.T) {
	rt := newRuntime(t)
	path := writePrefsFile(t, rt, map[string]any{"custom_cli_profiles": []any{
		map[string]any{"name": "Open Router", "settings_json": `{"env":{}}`},
	}})
	p := loadPrefs(t, rt)
	if p.CustomCLIProfiles[0].SettingsJSON != `{"env":{}}` {
		t.Fatalf("settings_json = %q", p.CustomCLIProfiles[0].SettingsJSON)
	}
	profile := filepath.Join(os.Getenv("HOME"), ".claude", "settings.jean.open-router.json")
	if got := string(readFile(t, profile)); got != `{"env":{}}` {
		t.Fatalf("profile file = %q", got)
	}
	var onDisk AppPreferences
	mustDecode(t, readFile(t, path), &onDisk)
	if onDisk.CustomCLIProfiles[0].SettingsJSON != "" {
		t.Fatal("preferences.json still holds the profile settings")
	}
}

func TestCorruptPreferencesFileIsAnError(t *testing.T) {
	rt := newRuntime(t)
	if err := os.WriteFile(filepath.Join(rt.DataDir, "preferences.json"), []byte("{ nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := dispatch(t, rt, "load_preferences", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to parse preferences: ") {
		t.Fatalf("err = %v", err)
	}
}

// --- save_preferences / patch_preferences ---

func TestSavePreferencesWritesStableBytesAndInvalidates(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(t, rt)
	p := Default()
	p.Keybindings = map[string]string{"open_git_diff": "mod+g", "focus_chat_input": "mod+k", "execute_run": "mod+shift+r"}
	mustDispatch(t, rt, "save_preferences", map[string]any{"preferences": p})
	first := readFile(t, filepath.Join(rt.DataDir, "preferences.json"))
	if !strings.HasSuffix(string(first), "}\n") {
		t.Fatal("file does not end with a newline")
	}

	// Load + save of an unchanged file must give identical bytes (issue #917).
	reloaded := mustDispatch(t, rt, "load_preferences", nil)
	mustDispatch(t, rt, "save_preferences", map[string]json.RawMessage{"preferences": reloaded})
	if second := readFile(t, filepath.Join(rt.DataDir, "preferences.json")); string(first) != string(second) {
		t.Fatalf("resave changed bytes\n%s", firstDiff(second, first))
	}
	if got := events(); len(got) != 2 || strings.Join(got[0], ",") != "preferences" {
		t.Fatalf("events = %v", got)
	}
}

func TestSavePreferencesGeneratesTokenAndForcesJeanMCP(t *testing.T) {
	rt := newRuntime(t)
	p := Default()
	p.JeanMCPEnabled = false
	mustDispatch(t, rt, "save_preferences", map[string]any{"preferences": p})
	saved := loadPrefs(t, rt)
	if saved.HTTPServerToken == nil || len(*saved.HTTPServerToken) != 43 || !saved.JeanMCPEnabled {
		t.Fatalf("token=%v jean_mcp=%v", saved.HTTPServerToken, saved.JeanMCPEnabled)
	}
	token := *saved.HTTPServerToken
	mustDispatch(t, rt, "save_preferences", map[string]any{"preferences": saved})
	if *loadPrefs(t, rt).HTTPServerToken != token {
		t.Fatal("an existing token was replaced")
	}
}

func TestSavePreferencesValidatesInput(t *testing.T) {
	rt := newRuntime(t)
	p := Default()
	p.Theme = "neon"
	wantError(t, rt, "save_preferences", map[string]any{"preferences": p}, "Invalid theme: must be 'light', 'dark', or 'system'")
	wantError(t, rt, "save_preferences", map[string]any{}, "Missing field: preferences")

	for host, want := range map[string]string{
		"http://dev.example.com": "Enter a hostname or IP address, without a scheme, port, or path",
		"dev.example.com:3000":   "Enter a hostname or IP address, without a port",
		"bad_host!":              "Enter a hostname or IP address",
	} {
		p := Default()
		p.BrowserDefaultHost = ptr(host)
		wantError(t, rt, "save_preferences", map[string]any{"preferences": p}, want)
	}
	if platform.Exists(filepath.Join(rt.DataDir, "preferences.json")) {
		t.Fatal("an invalid save wrote the file")
	}
}

func TestSavePreferencesNormalizesBrowserDefaultHost(t *testing.T) {
	rt := newRuntime(t)
	for in, want := range map[string]*string{
		"   ":             nil,
		" LocalHost ":     ptr("localhost"),
		"127.0.0.1":       ptr("127.0.0.1"),
		"[::1]":           ptr("::1"),
		"Dev.Example.COM": ptr("dev.example.com"),
	} {
		p := Default()
		p.BrowserDefaultHost = ptr(in)
		mustDispatch(t, rt, "save_preferences", map[string]any{"preferences": p})
		if got := loadPrefs(t, rt).BrowserDefaultHost; !equalStringPtr(got, want) {
			t.Errorf("%q saved as %v", in, got)
		}
	}
}

func TestBeforeSaveHookSeesOldPreferencesAndCanAbort(t *testing.T) {
	rt := newRuntime(t)
	mustDispatch(t, rt, "save_preferences", map[string]any{"preferences": Default()})
	before := readFile(t, filepath.Join(rt.DataDir, "preferences.json"))

	var sawOldToken bool
	beforeSaveTest = func(old, next *AppPreferences) error {
		sawOldToken = old != nil && old.HTTPServerToken != nil
		return errors.New("projects storage failed")
	}
	t.Cleanup(func() { beforeSaveTest = nil })
	p := Default()
	p.SentryAuthToken = ptr("new")
	wantError(t, rt, "save_preferences", map[string]any{"preferences": p}, "projects storage failed")
	if !sawOldToken {
		t.Fatal("hook did not receive the stored preferences")
	}
	if after := readFile(t, filepath.Join(rt.DataDir, "preferences.json")); string(after) != string(before) {
		t.Fatal("aborted save changed the file")
	}
}

func TestPatchPreferencesMergesTopLevelKeys(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(t, rt)
	writePrefsFile(t, rt, map[string]any{"theme": "light", "provider_accounts": []any{map[string]any{"id": "acct-1"}}})
	mustDispatch(t, rt, "patch_preferences", map[string]any{"patch": map[string]any{
		"gemini_cli_source":   "path", // old key of antigravity_cli_source
		"magic_prompt_modes":  map[string]any{"review_comments_mode": "yolo"},
		"default_backend":     "codex",
		"unknown_future_flag": true,
	}})
	p := loadPrefs(t, rt)
	if p.Theme != "light" || p.AntigravityCLISource != "path" || p.DefaultBackend != "codex" ||
		p.MagicPromptModes.ReviewCommentsMode != "yolo" || p.MagicPromptModes.InvestigateIssueMode != "plan" {
		t.Fatalf("merge result: %+v", p)
	}
	raw := string(readFile(t, filepath.Join(rt.DataDir, "preferences.json")))
	if strings.Contains(raw, "provider_accounts") || strings.Contains(raw, "unknown_future_flag") {
		t.Fatal("unknown keys survived the save")
	}
	if got := events(); len(got) != 1 || got[0][0] != "preferences" {
		t.Fatalf("events = %v", got)
	}
	wantError(t, rt, "patch_preferences", map[string]any{}, "Missing field: patch")
	if _, err := dispatch(t, rt, "patch_preferences", map[string]any{"patch": map[string]any{"ui_font_size": "big"}}); err == nil ||
		!strings.HasPrefix(err.Error(), "Merge error: ") {
		t.Fatalf("bad value error = %v", err)
	}
}

// --- server preferences ---

func TestServerPreferencesExcludeClientFieldsAndRedactSecrets(t *testing.T) {
	rt := newRuntime(t)
	p := Default()
	p.Theme = "light"
	p.FavoriteModels = []string{"codex:gpt-5.6-sol"}
	p.LinearAPIKey = ptr("secret")
	p.PlaneAPIKey = ptr("plane-secret")
	p.OrbitAPIToken = ptr("orb_secret")
	p.BrowserDefaultHost = ptr("dev.example.com")
	mustDispatch(t, rt, "save_preferences", map[string]any{"preferences": p})

	var env struct {
		SchemaVersion int            `json:"schemaVersion"`
		Revision      string         `json:"revision"`
		Preferences   map[string]any `json:"preferences"`
	}
	mustDecode(t, mustDispatch(t, rt, "get_server_preferences", nil), &env)
	v := env.Preferences
	for _, absent := range []string{"theme", "keybindings", "linear_api_key", "plane_api_key", "orbit_api_token", "http_server_token"} {
		if _, ok := v[absent]; ok {
			t.Errorf("%s leaked into server preferences", absent)
		}
	}
	if v["linear_api_key_configured"] != true || v["plane_api_key_configured"] != true || v["orbit_api_token_configured"] != true ||
		v["http_server_token_configured"] != true || v["sentry_auth_token_configured"] != false {
		t.Errorf("configured flags wrong: %v", v)
	}
	if v["browser_default_host"] != "dev.example.com" || v["jean_mcp_enabled"] != true || env.SchemaVersion != 1 {
		t.Errorf("server values wrong: %v", v)
	}
}

func TestUpdateServerPreferencesUsesTheRevision(t *testing.T) {
	rt := newRuntime(t)
	events := recordEvents(t, rt)
	var env ServerPreferencesEnvelope
	mustDecode(t, mustDispatch(t, rt, "get_server_preferences", nil), &env)

	wantError(t, rt, "update_server_preferences", map[string]any{"patch": map[string]any{}, "expectedRevision": "1"},
		"Server preferences changed; reload settings and try again")
	wantError(t, rt, "update_server_preferences", map[string]any{"patch": []any{}, "expectedRevision": env.Revision},
		"Preference patch must be an object")
	wantError(t, rt, "update_server_preferences", map[string]any{"patch": map[string]any{"zoom_level": 90, "theme": "light"}, "expectedRevision": env.Revision},
		"'theme' is a client-only preference")
	wantError(t, rt, "update_server_preferences", map[string]any{"patch": map[string]any{}}, "Missing field: expected_revision")
	if len(events()) != 0 {
		t.Fatal("a failed update invalidated caches")
	}

	var updated ServerPreferencesEnvelope
	mustDecode(t, mustDispatch(t, rt, "update_server_preferences", map[string]any{
		"patch": map[string]any{"default_backend": "codex"}, "expected_revision": env.Revision,
	}), &updated)
	if updated.Revision == env.Revision || updated.Preferences["default_backend"] != "codex" {
		t.Fatalf("update result: %+v", updated)
	}
	if got := events(); len(got) != 1 || strings.Join(got[0], ",") != "preferences,server-preferences" {
		t.Fatalf("events = %v", got)
	}
	wantError(t, rt, "update_server_preferences", map[string]any{"patch": map[string]any{}, "expectedRevision": env.Revision},
		"Server preferences changed; reload settings and try again")
}

func TestGetServerPlatform(t *testing.T) {
	out := mustDispatch(t, newRuntime(t), "get_server_platform", nil)
	if s := string(out); s != `"linux"` && s != `"mac"` && s != `"windows"` {
		t.Fatalf("platform = %s", s)
	}
}

func TestEditorDetectedOnceAndSavedChoiceWins(t *testing.T) {
	rt := newRuntime(t)
	RegisterEditorDetector(func() string { return "vscode" })
	t.Cleanup(func() { RegisterEditorDetector(nil) })
	if p := loadPrefs(t, rt); p.Editor != "vscode" {
		t.Fatal(p.Editor)
	}
	RegisterEditorDetector(func() string { return "cursor" })
	if p := loadPrefs(t, rt); p.Editor != "vscode" {
		t.Fatal(p.Editor)
	}
	writePrefsFile(t, rt, map[string]any{"editor": "zed", "chrome_enabled": true, "default_execution_mode": "yolo"})
	if p := loadPrefs(t, rt); p.Editor != "zed" || !p.ChromeEnabled || p.DefaultExecutionMode != "yolo" {
		t.Fatal("saved settings changed")
	}
}
