// Preferences and UI state structs with their defaults. Hand-maintained.

package preferences

import "encoding/json"

type AppPreferences struct {
	Theme                           string                      `json:"theme"`
	SelectedModel                   string                      `json:"selected_model"`
	ThinkingLevel                   string                      `json:"thinking_level"`
	DefaultEffortLevel              string                      `json:"default_effort_level"`
	Terminal                        string                      `json:"terminal"`
	TerminalRenderer                string                      `json:"terminal_renderer"`
	TerminalFont                    string                      `json:"terminal_font"`
	TerminalFontSize                uint32                      `json:"terminal_font_size"`
	TerminalFontCustom              *string                     `json:"terminal_font_custom"`
	TerminalShell                   *string                     `json:"terminal_shell"`
	TerminalShellArgs               *string                     `json:"terminal_shell_args"`
	Editor                          string                      `json:"editor"`
	OpenIn                          string                      `json:"open_in"`
	AutoBranchNaming                bool                        `json:"auto_branch_naming"`
	BranchNamingModel               string                      `json:"branch_naming_model"`
	AutoSessionNaming               bool                        `json:"auto_session_naming"`
	SessionNamingModel              string                      `json:"session_naming_model"`
	UIFontSize                      uint32                      `json:"ui_font_size"`
	ChatFontSize                    uint32                      `json:"chat_font_size"`
	UIFont                          string                      `json:"ui_font"`
	ChatFont                        string                      `json:"chat_font"`
	FontWeight                      string                      `json:"font_weight"`
	Keybindings                     map[string]string           `json:"keybindings"`
	AppliedKeybindingMigrations     []string                    `json:"applied_keybinding_migrations"`
	SyntaxThemeDark                 string                      `json:"syntax_theme_dark"`
	SyntaxThemeLight                string                      `json:"syntax_theme_light"`
	KeepAIServersWarm               bool                        `json:"keep_ai_servers_warm"`
	MagicPrompts                    MagicPrompts                `json:"magic_prompts"`
	MagicPromptModels               MagicPromptModels           `json:"magic_prompt_models"`
	MagicCodeReviewConfigs          []MagicCodeReviewConfig     `json:"magic_code_review_configs"`
	MagicPromptProviders            MagicPromptProviders        `json:"magic_prompt_providers"`
	MagicPromptBackends             MagicPromptBackends         `json:"magic_prompt_backends"`
	MagicPromptEfforts              MagicPromptReasoningEfforts `json:"magic_prompt_efforts"`
	MagicPromptModes                MagicPromptModes            `json:"magic_prompt_modes"`
	MagicPromptOptions              MagicPromptOptions          `json:"magic_prompt_options"`
	CustomMagicCommands             []MagicCommand              `json:"custom_magic_commands"`
	MagicModelsAutoInitialized      bool                        `json:"magic_models_auto_initialized"`
	CommitCloseIssue                bool                        `json:"commit_close_issue"`
	FileEditMode                    string                      `json:"file_edit_mode"`
	AILanguage                      string                      `json:"ai_language"`
	WaitingSound                    string                      `json:"waiting_sound"`
	ReviewSound                     string                      `json:"review_sound"`
	WebAccessSoundsEnabled          bool                        `json:"web_access_sounds_enabled"`
	DesktopNotificationsEnabled     bool                        `json:"desktop_notifications_enabled"`
	PushHideSessionNames            bool                        `json:"push_hide_session_names"`
	PushMutedKinds                  []string                    `json:"push_muted_kinds"`
	PushAwayMinutes                 int                         `json:"push_away_minutes"`
	HTTPServerEnabled               bool                        `json:"http_server_enabled"`
	HTTPServerAutoStart             bool                        `json:"http_server_auto_start"`
	HTTPServerPort                  uint16                      `json:"http_server_port"`
	HTTPServerToken                 *string                     `json:"http_server_token"`
	HTTPServerBindHost              *string                     `json:"http_server_bind_host"`
	HTTPServerLocalhostOnly         bool                        `json:"http_server_localhost_only"`
	HTTPServerTokenRequired         bool                        `json:"http_server_token_required"`
	AutoPullBaseBranch              bool                        `json:"auto_pull_base_branch"`
	AutoDeleteWorktreeOnPRMerged    bool                        `json:"auto_delete_worktree_on_pr_merged"`
	DebugModeEnabled                bool                        `json:"debug_mode_enabled"`
	DefaultEnabledMCPServers        []string                    `json:"default_enabled_mcp_servers"`
	KnownMCPServers                 []string                    `json:"known_mcp_servers"`
	HasSeenFeatureTour              bool                        `json:"has_seen_feature_tour"`
	HasSeenJeanConfigWizard         bool                        `json:"has_seen_jean_config_wizard"`
	HasSeenJeanMCPIntro             bool                        `json:"has_seen_jean_mcp_intro"`
	HasSeenExternalDisplayZoomTip   bool                        `json:"has_seen_external_display_zoom_tip"`
	ShowFullFilePath                bool                        `json:"show_full_file_path"`
	SpellcheckEnabled               bool                        `json:"spellcheck_enabled"`
	ChromeEnabled                   bool                        `json:"chrome_enabled"`
	ZoomLevel                       uint32                      `json:"zoom_level"`
	MobileZoomLevel                 uint32                      `json:"mobile_zoom_level"`
	SyncZoomLevels                  bool                        `json:"sync_zoom_levels"`
	CustomCLIProfiles               []CustomCliProfile          `json:"custom_cli_profiles"`
	CustomClaudeModels              []string                    `json:"custom_claude_models"`
	DefaultProvider                 *string                     `json:"default_provider"`
	CustomCodexProviders            []CodexProviderProfile      `json:"custom_codex_providers"`
	DefaultCodexProvider            *string                     `json:"default_codex_provider"`
	CustomPiProviders               []PiProviderProfile         `json:"custom_pi_providers"`
	FavoriteModels                  []string                    `json:"favorite_models"`
	FavoritePackageScripts          []string                    `json:"favorite_package_scripts"`
	FavoriteBaseBranches            []string                    `json:"favorite_base_branches"`
	FavoriteMagicOptions            []string                    `json:"favorite_magic_options"`
	FastModeModels                  []string                    `json:"fast_mode_models"`
	OpinionatedAutoUpdate           []string                    `json:"opinionated_auto_update"`
	CanvasLayout                    string                      `json:"canvas_layout"`
	DefaultExecutionMode            string                      `json:"default_execution_mode"`
	DefaultBackend                  string                      `json:"default_backend"`
	DisabledBackends                []string                    `json:"disabled_backends"`
	DefaultNewSessionKind           string                      `json:"default_new_session_kind"`
	SelectedCodexModel              string                      `json:"selected_codex_model"`
	SelectedOpencodeModel           string                      `json:"selected_opencode_model"`
	SelectedCursorModel             string                      `json:"selected_cursor_model"`
	SelectedPiModel                 string                      `json:"selected_pi_model"`
	SelectedCommandcodeModel        string                      `json:"selected_commandcode_model"`
	SelectedGrokModel               string                      `json:"selected_grok_model"`
	SelectedKimiModel               string                      `json:"selected_kimi_model"`
	SelectedDevinModel              string                      `json:"selected_devin_model"`
	SelectedAntigravityModel        string                      `json:"selected_antigravity_model"`
	SelectedMuseModel               string                      `json:"selected_muse_model"`
	SelectedKiroModel               string                      `json:"selected_kiro_model"`
	SelectedKiroAgent               *string                     `json:"selected_kiro_agent"`
	SelectedCopilotModel            string                      `json:"selected_copilot_model"`
	DefaultCodexReasoningEffort     string                      `json:"default_codex_reasoning_effort"`
	DefaultCodexModelVerbosity      string                      `json:"default_codex_model_verbosity"`
	DefaultGrokReasoningEffort      string                      `json:"default_grok_reasoning_effort"`
	CodexGoalExecutionMode          string                      `json:"codex_goal_execution_mode"`
	CodexAutoSteerEnabled           bool                        `json:"codex_auto_steer_enabled"`
	OpencodeAutoSteerEnabled        bool                        `json:"opencode_auto_steer_enabled"`
	ClaudeAutoSteerEnabled          bool                        `json:"claude_auto_steer_enabled"`
	CLIExtraArgs                    map[string]string           `json:"cli_extra_args"`
	ClaudeAutoCompactWindow         *string                     `json:"claude_auto_compact_window"`
	CodexAutoCompactTokenLimit      *uint64                     `json:"codex_auto_compact_token_limit"`
	CodexMaxAgentThreads            uint32                      `json:"codex_max_agent_threads"`
	ClaudeMaxConcurrentSubagents    *uint32                     `json:"claude_max_concurrent_subagents"`
	CopilotMaxConcurrentSubagents   *uint32                     `json:"copilot_max_concurrent_subagents"`
	OpencodeAutoCompact             *bool                       `json:"opencode_auto_compact"`
	PiAutoCompact                   *bool                       `json:"pi_auto_compact"`
	PiAutoSteerEnabled              bool                        `json:"pi_auto_steer_enabled"`
	PiAgentOwnsPolicy               bool                        `json:"pi_agent_owns_policy"`
	GrokAutoSteerEnabled            bool                        `json:"grok_auto_steer_enabled"`
	KimiAutoSteerEnabled            bool                        `json:"kimi_auto_steer_enabled"`
	AntigravityAutoSteerEnabled     bool                        `json:"antigravity_auto_steer_enabled"`
	BuildModel                      *string                     `json:"build_model"`
	YoloModel                       *string                     `json:"yolo_model"`
	BuildBackend                    *string                     `json:"build_backend"`
	YoloBackend                     *string                     `json:"yolo_backend"`
	BuildThinkingLevel              *string                     `json:"build_thinking_level"`
	YoloThinkingLevel               *string                     `json:"yolo_thinking_level"`
	BuildEffortLevel                *string                     `json:"build_effort_level"`
	YoloEffortLevel                 *string                     `json:"yolo_effort_level"`
	ParallelReviewMode              string                      `json:"parallel_review_mode"`
	ParallelReviewBackend           *string                     `json:"parallel_review_backend"`
	ParallelReviewModel             *string                     `json:"parallel_review_model"`
	ParallelReviewEffortLevel       *string                     `json:"parallel_review_effort_level"`
	LinearAPIKey                    *string                     `json:"linear_api_key,omitempty"`
	PlaneAPIKey                     *string                     `json:"plane_api_key,omitempty"`
	PlaneWorkspaceSlug              *string                     `json:"plane_workspace_slug,omitempty"`
	PlaneBaseURL                    *string                     `json:"plane_base_url,omitempty"`
	OrbitAPIToken                   *string                     `json:"orbit_api_token,omitempty"`
	OrbitBaseURL                    *string                     `json:"orbit_base_url,omitempty"`
	SentryAuthToken                 *string                     `json:"sentry_auth_token,omitempty"`
	ClaudeCLISource                 string                      `json:"claude_cli_source"`
	CodexCLISource                  string                      `json:"codex_cli_source"`
	OpencodeCLISource               string                      `json:"opencode_cli_source"`
	GrokCLISource                   string                      `json:"grok_cli_source"`
	KimiCLISource                   string                      `json:"kimi_cli_source"`
	DevinCLISource                  string                      `json:"devin_cli_source"`
	AntigravityCLISource            string                      `json:"antigravity_cli_source"`
	MuseCLISource                   string                      `json:"muse_cli_source"`
	KiroCLISource                   string                      `json:"kiro_cli_source"`
	CopilotCLISource                string                      `json:"copilot_cli_source"`
	GHCLISource                     string                      `json:"gh_cli_source"`
	GlabCLISource                   string                      `json:"glab_cli_source"`
	TeaCLISource                    string                      `json:"tea_cli_source"`
	WSLModeChosen                   bool                        `json:"wsl_mode_chosen"`
	WSLEnabled                      bool                        `json:"wsl_enabled"`
	WSLDistro                       string                      `json:"wsl_distro"`
	PiCLISource                     string                      `json:"pi_cli_source"`
	CommandcodeCLISource            string                      `json:"commandcode_cli_source"`
	CoderabbitCLISource             string                      `json:"coderabbit_cli_source"`
	WindowVibrancy                  bool                        `json:"window_vibrancy"`
	FinishedSessionAnimationEnabled bool                        `json:"finished_session_animation_enabled"`
	TerminalBackground              string                      `json:"terminal_background"`
	TerminalBackgroundCustom        *string                     `json:"terminal_background_custom"`
	AutoUpdateAIBackends            bool                        `json:"auto_update_ai_backends"`
	JeanMCPEnabled                  bool                        `json:"jean_mcp_enabled"`
	JeanMCPMaxDepth                 uint32                      `json:"jean_mcp_max_depth"`
	JeanMCPRateLimitPerMinute       uint32                      `json:"jean_mcp_rate_limit_per_minute"`
	CommandcodeMaxTurns             uint32                      `json:"commandcode_max_turns"`
	AgentBrowserEnabled             bool                        `json:"agent_browser_enabled"`
	BrowserDefaultHost              *string                     `json:"browser_default_host,omitempty"`
}

// defaultAppPreferences returns the default AppPreferences.
func defaultOpinionatedAutoUpdate() []string {
	return []string{"rtk", "caveman", "superpowers", "pstack", "tstack", "security-audit"}
}

func defaultAppPreferences() AppPreferences {
	return AppPreferences{
		Theme:                           "dark",
		SelectedModel:                   "claude-opus-5-5",
		ThinkingLevel:                   "ultrathink",
		DefaultEffortLevel:              "high",
		Terminal:                        defaultTerminal(),
		TerminalRenderer:                "xterm",
		TerminalFont:                    "jetbrains-mono",
		TerminalFontSize:                13,
		TerminalFontCustom:              nil,
		TerminalShell:                   nil,
		TerminalShellArgs:               nil,
		Editor:                          "zed",
		OpenIn:                          "editor",
		AutoBranchNaming:                true,
		BranchNamingModel:               "sonnet",
		AutoSessionNaming:               true,
		SessionNamingModel:              "sonnet",
		UIFontSize:                      16,
		ChatFontSize:                    16,
		UIFont:                          "geist",
		ChatFont:                        "geist",
		FontWeight:                      "normal",
		Keybindings:                     defaultKeybindings(),
		AppliedKeybindingMigrations:     []string{},
		SyntaxThemeDark:                 "vitesse-black",
		SyntaxThemeLight:                "github-light",
		KeepAIServersWarm:               true,
		MagicPrompts:                    defaultMagicPrompts(),
		MagicPromptModels:               defaultMagicPromptModels(),
		MagicCodeReviewConfigs:          []MagicCodeReviewConfig{},
		MagicPromptProviders:            defaultMagicPromptProviders(),
		MagicPromptBackends:             defaultMagicPromptBackends(),
		MagicPromptEfforts:              defaultMagicPromptReasoningEfforts(),
		MagicPromptModes:                defaultMagicPromptModes(),
		MagicPromptOptions:              defaultMagicPromptOptions(),
		CustomMagicCommands:             []MagicCommand{},
		MagicModelsAutoInitialized:      false,
		CommitCloseIssue:                false,
		FileEditMode:                    "inline",
		AILanguage:                      "",
		WaitingSound:                    "none",
		ReviewSound:                     "none",
		WebAccessSoundsEnabled:          true,
		DesktopNotificationsEnabled:     true,
		PushHideSessionNames:            false,
		PushMutedKinds:                  []string{},
		PushAwayMinutes:                 1,
		HTTPServerEnabled:               false,
		HTTPServerAutoStart:             false,
		HTTPServerPort:                  3456,
		HTTPServerToken:                 nil,
		HTTPServerBindHost:              nil,
		HTTPServerLocalhostOnly:         true,
		HTTPServerTokenRequired:         true,
		AutoPullBaseBranch:              true,
		AutoDeleteWorktreeOnPRMerged:    true,
		DebugModeEnabled:                false,
		DefaultEnabledMCPServers:        []string{},
		KnownMCPServers:                 []string{},
		HasSeenFeatureTour:              false,
		HasSeenJeanConfigWizard:         false,
		HasSeenJeanMCPIntro:             false,
		HasSeenExternalDisplayZoomTip:   false,
		ShowFullFilePath:                false,
		SpellcheckEnabled:               true,
		ChromeEnabled:                   false,
		ZoomLevel:                       100,
		MobileZoomLevel:                 100,
		SyncZoomLevels:                  true,
		CustomCLIProfiles:               []CustomCliProfile{},
		CustomClaudeModels:              []string{},
		DefaultProvider:                 nil,
		CustomCodexProviders:            []CodexProviderProfile{},
		DefaultCodexProvider:            nil,
		CustomPiProviders:               []PiProviderProfile{},
		FavoriteModels:                  []string{},
		FavoritePackageScripts:          []string{},
		FavoriteBaseBranches:            []string{},
		FavoriteMagicOptions:            []string{},
		FastModeModels:                  []string{},
		OpinionatedAutoUpdate:           defaultOpinionatedAutoUpdate(),
		CanvasLayout:                    "list",
		DefaultExecutionMode:            "supervised",
		DefaultBackend:                  "claude",
		DisabledBackends:                []string{},
		DefaultNewSessionKind:           "chat",
		SelectedCodexModel:              "gpt-6.3-astra",
		SelectedOpencodeModel:           "opencode/gpt-6.1-sol",
		SelectedCursorModel:             "cursor/auto",
		SelectedPiModel:                 "pi/sonnet",
		SelectedCommandcodeModel:        "commandcode/default",
		SelectedGrokModel:               "grok/grok-4.6",
		SelectedKimiModel:               "kimi/default",
		SelectedDevinModel:              "devin/default",
		SelectedAntigravityModel:        "antigravity/auto",
		SelectedMuseModel:               "muse/default",
		SelectedKiroModel:               "kiro/auto",
		SelectedCopilotModel:            "copilot/auto",
		DefaultCodexReasoningEffort:     "high",
		DefaultCodexModelVerbosity:      "medium",
		DefaultGrokReasoningEffort:      "high",
		CodexGoalExecutionMode:          "build",
		CodexAutoSteerEnabled:           true,
		OpencodeAutoSteerEnabled:        true,
		ClaudeAutoSteerEnabled:          true,
		CLIExtraArgs:                    map[string]string{},
		ClaudeAutoCompactWindow:         nil,
		CodexAutoCompactTokenLimit:      nil,
		CodexMaxAgentThreads:            3,
		ClaudeMaxConcurrentSubagents:    nil,
		CopilotMaxConcurrentSubagents:   nil,
		OpencodeAutoCompact:             nil,
		PiAutoCompact:                   nil,
		PiAutoSteerEnabled:              true,
		PiAgentOwnsPolicy:               false,
		GrokAutoSteerEnabled:            true,
		KimiAutoSteerEnabled:            false,
		AntigravityAutoSteerEnabled:     false,
		BuildModel:                      nil,
		YoloModel:                       nil,
		BuildBackend:                    nil,
		YoloBackend:                     nil,
		BuildThinkingLevel:              nil,
		YoloThinkingLevel:               nil,
		BuildEffortLevel:                nil,
		YoloEffortLevel:                 nil,
		ParallelReviewMode:              "parent",
		ParallelReviewBackend:           nil,
		ParallelReviewModel:             nil,
		ParallelReviewEffortLevel:       nil,
		LinearAPIKey:                    nil,
		PlaneAPIKey:                     nil,
		PlaneWorkspaceSlug:              nil,
		PlaneBaseURL:                    nil,
		OrbitAPIToken:                   nil,
		OrbitBaseURL:                    nil,
		SentryAuthToken:                 nil,
		ClaudeCLISource:                 "jean",
		CodexCLISource:                  "jean",
		OpencodeCLISource:               "jean",
		GrokCLISource:                   "jean",
		KimiCLISource:                   "jean",
		DevinCLISource:                  "jean",
		AntigravityCLISource:            "jean",
		MuseCLISource:                   "jean",
		KiroCLISource:                   "jean",
		CopilotCLISource:                "jean",
		GHCLISource:                     "jean",
		GlabCLISource:                   "jean",
		TeaCLISource:                    "jean",
		WSLModeChosen:                   false,
		WSLEnabled:                      false,
		WSLDistro:                       "",
		PiCLISource:                     "jean",
		CommandcodeCLISource:            "jean",
		CoderabbitCLISource:             "jean",
		WindowVibrancy:                  false,
		FinishedSessionAnimationEnabled: true,
		TerminalBackground:              "auto",
		TerminalBackgroundCustom:        nil,
		AutoUpdateAIBackends:            true,
		JeanMCPEnabled:                  true,
		JeanMCPMaxDepth:                 3,
		JeanMCPRateLimitPerMinute:       20,
		CommandcodeMaxTurns:             30,
		AgentBrowserEnabled:             true,
		BrowserDefaultHost:              nil,
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *AppPreferences) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "AppPreferences")
	if err != nil {
		return err
	}
	container := defaultAppPreferences()
	*x = AppPreferences{
		Theme:                           container.Theme,
		SelectedModel:                   "claude-opus-5-5",
		ThinkingLevel:                   "ultrathink",
		DefaultEffortLevel:              "high",
		Terminal:                        defaultTerminal(),
		TerminalRenderer:                "xterm",
		TerminalFont:                    "jetbrains-mono",
		TerminalFontSize:                13,
		TerminalFontCustom:              nil,
		TerminalShell:                   nil,
		TerminalShellArgs:               nil,
		Editor:                          "zed",
		OpenIn:                          "editor",
		AutoBranchNaming:                true,
		BranchNamingModel:               "sonnet",
		AutoSessionNaming:               true,
		SessionNamingModel:              "sonnet",
		UIFontSize:                      16,
		ChatFontSize:                    16,
		UIFont:                          "geist",
		ChatFont:                        "geist",
		FontWeight:                      "normal",
		Keybindings:                     defaultKeybindings(),
		AppliedKeybindingMigrations:     []string{},
		SyntaxThemeDark:                 "vitesse-black",
		SyntaxThemeLight:                "github-light",
		KeepAIServersWarm:               true,
		MagicPrompts:                    defaultMagicPrompts(),
		MagicPromptModels:               defaultMagicPromptModels(),
		MagicCodeReviewConfigs:          []MagicCodeReviewConfig{},
		MagicPromptProviders:            defaultMagicPromptProviders(),
		MagicPromptBackends:             defaultMagicPromptBackends(),
		MagicPromptEfforts:              defaultMagicPromptReasoningEfforts(),
		MagicPromptModes:                defaultMagicPromptModes(),
		MagicPromptOptions:              defaultMagicPromptOptions(),
		CustomMagicCommands:             []MagicCommand{},
		MagicModelsAutoInitialized:      false,
		CommitCloseIssue:                false,
		FileEditMode:                    "inline",
		AILanguage:                      "",
		WaitingSound:                    "none",
		ReviewSound:                     "none",
		WebAccessSoundsEnabled:          true,
		DesktopNotificationsEnabled:     true,
		PushHideSessionNames:            false,
		PushMutedKinds:                  []string{},
		PushAwayMinutes:                 1,
		HTTPServerEnabled:               false,
		HTTPServerAutoStart:             false,
		HTTPServerPort:                  3456,
		HTTPServerToken:                 nil,
		HTTPServerBindHost:              nil,
		HTTPServerLocalhostOnly:         false,
		HTTPServerTokenRequired:         true,
		AutoPullBaseBranch:              true,
		AutoDeleteWorktreeOnPRMerged:    true,
		DebugModeEnabled:                false,
		DefaultEnabledMCPServers:        []string{},
		KnownMCPServers:                 []string{},
		HasSeenFeatureTour:              false,
		HasSeenJeanConfigWizard:         false,
		HasSeenJeanMCPIntro:             false,
		HasSeenExternalDisplayZoomTip:   false,
		ShowFullFilePath:                false,
		SpellcheckEnabled:               true,
		ChromeEnabled:                   false,
		ZoomLevel:                       100,
		MobileZoomLevel:                 100,
		SyncZoomLevels:                  true,
		CustomCLIProfiles:               []CustomCliProfile{},
		CustomClaudeModels:              []string{},
		DefaultProvider:                 nil,
		CustomCodexProviders:            []CodexProviderProfile{},
		DefaultCodexProvider:            nil,
		CustomPiProviders:               []PiProviderProfile{},
		FavoriteModels:                  []string{},
		FavoritePackageScripts:          []string{},
		FavoriteBaseBranches:            []string{},
		FavoriteMagicOptions:            []string{},
		FastModeModels:                  []string{},
		OpinionatedAutoUpdate:           defaultOpinionatedAutoUpdate(),
		CanvasLayout:                    "list",
		DefaultExecutionMode:            "supervised",
		DefaultBackend:                  "claude",
		DisabledBackends:                []string{},
		DefaultNewSessionKind:           "chat",
		SelectedCodexModel:              "gpt-6.3-astra",
		SelectedOpencodeModel:           "opencode/gpt-6.1-sol",
		SelectedCursorModel:             "cursor/auto",
		SelectedPiModel:                 "pi/sonnet",
		SelectedCommandcodeModel:        "commandcode/default",
		SelectedGrokModel:               "grok/grok-4.6",
		SelectedKimiModel:               "kimi/default",
		SelectedDevinModel:              "devin/default",
		SelectedAntigravityModel:        "antigravity/auto",
		SelectedMuseModel:               "muse/default",
		SelectedKiroModel:               "kiro/auto",
		SelectedCopilotModel:            "copilot/auto",
		DefaultCodexReasoningEffort:     "high",
		DefaultCodexModelVerbosity:      "medium",
		DefaultGrokReasoningEffort:      "high",
		CodexGoalExecutionMode:          "build",
		CodexAutoSteerEnabled:           true,
		OpencodeAutoSteerEnabled:        true,
		ClaudeAutoSteerEnabled:          true,
		CLIExtraArgs:                    map[string]string{},
		ClaudeAutoCompactWindow:         nil,
		CodexAutoCompactTokenLimit:      nil,
		CodexMaxAgentThreads:            3,
		ClaudeMaxConcurrentSubagents:    nil,
		CopilotMaxConcurrentSubagents:   nil,
		OpencodeAutoCompact:             nil,
		PiAutoCompact:                   nil,
		PiAutoSteerEnabled:              true,
		PiAgentOwnsPolicy:               false,
		GrokAutoSteerEnabled:            true,
		KimiAutoSteerEnabled:            false,
		AntigravityAutoSteerEnabled:     false,
		BuildModel:                      nil,
		YoloModel:                       nil,
		BuildBackend:                    nil,
		YoloBackend:                     nil,
		BuildThinkingLevel:              nil,
		YoloThinkingLevel:               nil,
		BuildEffortLevel:                nil,
		YoloEffortLevel:                 nil,
		ParallelReviewMode:              "parent",
		ParallelReviewBackend:           nil,
		ParallelReviewModel:             nil,
		ParallelReviewEffortLevel:       nil,
		LinearAPIKey:                    nil,
		PlaneAPIKey:                     nil,
		PlaneWorkspaceSlug:              nil,
		PlaneBaseURL:                    nil,
		OrbitAPIToken:                   nil,
		OrbitBaseURL:                    nil,
		SentryAuthToken:                 nil,
		ClaudeCLISource:                 "jean",
		CodexCLISource:                  "jean",
		OpencodeCLISource:               "jean",
		GrokCLISource:                   "jean",
		KimiCLISource:                   "jean",
		DevinCLISource:                  "jean",
		AntigravityCLISource:            "jean",
		MuseCLISource:                   "jean",
		KiroCLISource:                   "jean",
		CopilotCLISource:                "jean",
		GHCLISource:                     "jean",
		GlabCLISource:                   "jean",
		TeaCLISource:                    "jean",
		WSLModeChosen:                   false,
		WSLEnabled:                      false,
		WSLDistro:                       "",
		PiCLISource:                     "jean",
		CommandcodeCLISource:            "jean",
		CoderabbitCLISource:             "jean",
		WindowVibrancy:                  false,
		FinishedSessionAnimationEnabled: true,
		TerminalBackground:              "auto",
		TerminalBackgroundCustom:        nil,
		AutoUpdateAIBackends:            true,
		JeanMCPEnabled:                  true,
		JeanMCPMaxDepth:                 3,
		JeanMCPRateLimitPerMinute:       20,
		CommandcodeMaxTurns:             30,
		AgentBrowserEnabled:             true,
		BrowserDefaultHost:              nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "theme", alias: "", required: false, nullable: false}, &x.Theme),
		decodeField(obj, fieldSpec{key: "selected_model", alias: "", required: false, nullable: false}, &x.SelectedModel),
		decodeField(obj, fieldSpec{key: "thinking_level", alias: "", required: false, nullable: false}, &x.ThinkingLevel),
		decodeField(obj, fieldSpec{key: "default_effort_level", alias: "", required: false, nullable: false}, &x.DefaultEffortLevel),
		decodeField(obj, fieldSpec{key: "terminal", alias: "", required: false, nullable: false}, &x.Terminal),
		decodeField(obj, fieldSpec{key: "terminal_renderer", alias: "", required: false, nullable: false}, &x.TerminalRenderer),
		decodeField(obj, fieldSpec{key: "terminal_font", alias: "", required: false, nullable: false}, &x.TerminalFont),
		decodeField(obj, fieldSpec{key: "terminal_font_size", alias: "", required: false, nullable: false}, &x.TerminalFontSize),
		decodeField(obj, fieldSpec{key: "terminal_font_custom", alias: "", required: false, nullable: true}, &x.TerminalFontCustom),
		decodeField(obj, fieldSpec{key: "terminal_shell", alias: "", required: false, nullable: true}, &x.TerminalShell),
		decodeField(obj, fieldSpec{key: "terminal_shell_args", alias: "", required: false, nullable: true}, &x.TerminalShellArgs),
		decodeField(obj, fieldSpec{key: "editor", alias: "", required: false, nullable: false}, &x.Editor),
		decodeField(obj, fieldSpec{key: "open_in", alias: "", required: false, nullable: false}, &x.OpenIn),
		decodeField(obj, fieldSpec{key: "auto_branch_naming", alias: "", required: false, nullable: false}, &x.AutoBranchNaming),
		decodeField(obj, fieldSpec{key: "branch_naming_model", alias: "", required: false, nullable: false}, &x.BranchNamingModel),
		decodeField(obj, fieldSpec{key: "auto_session_naming", alias: "", required: false, nullable: false}, &x.AutoSessionNaming),
		decodeField(obj, fieldSpec{key: "session_naming_model", alias: "", required: false, nullable: false}, &x.SessionNamingModel),
		decodeField(obj, fieldSpec{key: "ui_font_size", alias: "", required: false, nullable: false}, &x.UIFontSize),
		decodeField(obj, fieldSpec{key: "chat_font_size", alias: "", required: false, nullable: false}, &x.ChatFontSize),
		decodeField(obj, fieldSpec{key: "ui_font", alias: "", required: false, nullable: false}, &x.UIFont),
		decodeField(obj, fieldSpec{key: "chat_font", alias: "", required: false, nullable: false}, &x.ChatFont),
		decodeField(obj, fieldSpec{key: "font_weight", alias: "", required: false, nullable: false}, &x.FontWeight),
		decodeField(obj, fieldSpec{key: "keybindings", alias: "", required: false, nullable: false}, &x.Keybindings),
		decodeField(obj, fieldSpec{key: "applied_keybinding_migrations", alias: "", required: false, nullable: false}, &x.AppliedKeybindingMigrations),
		decodeField(obj, fieldSpec{key: "syntax_theme_dark", alias: "", required: false, nullable: false}, &x.SyntaxThemeDark),
		decodeField(obj, fieldSpec{key: "syntax_theme_light", alias: "", required: false, nullable: false}, &x.SyntaxThemeLight),
		decodeField(obj, fieldSpec{key: "keep_ai_servers_warm", alias: "", required: false, nullable: false}, &x.KeepAIServersWarm),
		decodeField(obj, fieldSpec{key: "magic_prompts", alias: "", required: false, nullable: false}, &x.MagicPrompts),
		decodeField(obj, fieldSpec{key: "magic_prompt_models", alias: "", required: false, nullable: false}, &x.MagicPromptModels),
		decodeField(obj, fieldSpec{key: "magic_code_review_configs", alias: "", required: false, nullable: false}, &x.MagicCodeReviewConfigs),
		decodeField(obj, fieldSpec{key: "magic_prompt_providers", alias: "", required: false, nullable: false}, &x.MagicPromptProviders),
		decodeField(obj, fieldSpec{key: "magic_prompt_backends", alias: "", required: false, nullable: false}, &x.MagicPromptBackends),
		decodeField(obj, fieldSpec{key: "magic_prompt_efforts", alias: "", required: false, nullable: false}, &x.MagicPromptEfforts),
		decodeField(obj, fieldSpec{key: "magic_prompt_modes", alias: "", required: false, nullable: false}, &x.MagicPromptModes),
		decodeField(obj, fieldSpec{key: "magic_prompt_options", alias: "", required: false, nullable: false}, &x.MagicPromptOptions),
		decodeField(obj, fieldSpec{key: "custom_magic_commands", alias: "", required: false, nullable: false}, &x.CustomMagicCommands),
		decodeField(obj, fieldSpec{key: "magic_models_auto_initialized", alias: "", required: false, nullable: false}, &x.MagicModelsAutoInitialized),
		decodeField(obj, fieldSpec{key: "commit_close_issue", alias: "", required: false, nullable: false}, &x.CommitCloseIssue),
		decodeField(obj, fieldSpec{key: "file_edit_mode", alias: "", required: false, nullable: false}, &x.FileEditMode),
		decodeField(obj, fieldSpec{key: "ai_language", alias: "", required: false, nullable: false}, &x.AILanguage),
		decodeField(obj, fieldSpec{key: "waiting_sound", alias: "", required: false, nullable: false}, &x.WaitingSound),
		decodeField(obj, fieldSpec{key: "review_sound", alias: "", required: false, nullable: false}, &x.ReviewSound),
		decodeField(obj, fieldSpec{key: "web_access_sounds_enabled", alias: "", required: false, nullable: false}, &x.WebAccessSoundsEnabled),
		decodeField(obj, fieldSpec{key: "desktop_notifications_enabled", alias: "", required: false, nullable: false}, &x.DesktopNotificationsEnabled),
		decodeField(obj, fieldSpec{key: "push_hide_session_names", alias: "", required: false, nullable: false}, &x.PushHideSessionNames),
		decodeField(obj, fieldSpec{key: "push_muted_kinds", alias: "", required: false, nullable: false}, &x.PushMutedKinds),
		decodeField(obj, fieldSpec{key: "push_away_minutes", alias: "", required: false, nullable: false}, &x.PushAwayMinutes),
		decodeField(obj, fieldSpec{key: "http_server_enabled", alias: "", required: false, nullable: false}, &x.HTTPServerEnabled),
		decodeField(obj, fieldSpec{key: "http_server_auto_start", alias: "", required: false, nullable: false}, &x.HTTPServerAutoStart),
		decodeField(obj, fieldSpec{key: "http_server_port", alias: "", required: false, nullable: false}, &x.HTTPServerPort),
		decodeField(obj, fieldSpec{key: "http_server_token", alias: "", required: false, nullable: true}, &x.HTTPServerToken),
		decodeField(obj, fieldSpec{key: "http_server_bind_host", alias: "", required: false, nullable: true}, &x.HTTPServerBindHost),
		decodeField(obj, fieldSpec{key: "http_server_localhost_only", alias: "", required: false, nullable: false}, &x.HTTPServerLocalhostOnly),
		decodeField(obj, fieldSpec{key: "http_server_token_required", alias: "", required: false, nullable: false}, &x.HTTPServerTokenRequired),
		decodeField(obj, fieldSpec{key: "auto_pull_base_branch", alias: "", required: false, nullable: false}, &x.AutoPullBaseBranch),
		decodeField(obj, fieldSpec{key: "auto_delete_worktree_on_pr_merged", alias: "", required: false, nullable: false}, &x.AutoDeleteWorktreeOnPRMerged),
		decodeField(obj, fieldSpec{key: "debug_mode_enabled", alias: "", required: false, nullable: false}, &x.DebugModeEnabled),
		decodeField(obj, fieldSpec{key: "default_enabled_mcp_servers", alias: "", required: false, nullable: false}, &x.DefaultEnabledMCPServers),
		decodeField(obj, fieldSpec{key: "known_mcp_servers", alias: "", required: false, nullable: false}, &x.KnownMCPServers),
		decodeField(obj, fieldSpec{key: "has_seen_feature_tour", alias: "", required: false, nullable: false}, &x.HasSeenFeatureTour),
		decodeField(obj, fieldSpec{key: "has_seen_jean_config_wizard", alias: "", required: false, nullable: false}, &x.HasSeenJeanConfigWizard),
		decodeField(obj, fieldSpec{key: "has_seen_jean_mcp_intro", alias: "", required: false, nullable: false}, &x.HasSeenJeanMCPIntro),
		decodeField(obj, fieldSpec{key: "has_seen_external_display_zoom_tip", alias: "", required: false, nullable: false}, &x.HasSeenExternalDisplayZoomTip),
		decodeField(obj, fieldSpec{key: "show_full_file_path", alias: "", required: false, nullable: false}, &x.ShowFullFilePath),
		decodeField(obj, fieldSpec{key: "spellcheck_enabled", alias: "", required: false, nullable: false}, &x.SpellcheckEnabled),
		decodeField(obj, fieldSpec{key: "chrome_enabled", alias: "", required: false, nullable: false}, &x.ChromeEnabled),
		decodeField(obj, fieldSpec{key: "zoom_level", alias: "", required: false, nullable: false}, &x.ZoomLevel),
		decodeField(obj, fieldSpec{key: "mobile_zoom_level", alias: "", required: false, nullable: false}, &x.MobileZoomLevel),
		decodeField(obj, fieldSpec{key: "sync_zoom_levels", alias: "", required: false, nullable: false}, &x.SyncZoomLevels),
		decodeField(obj, fieldSpec{key: "custom_cli_profiles", alias: "", required: false, nullable: false}, &x.CustomCLIProfiles),
		decodeField(obj, fieldSpec{key: "custom_claude_models", alias: "", required: false, nullable: false}, &x.CustomClaudeModels),
		decodeField(obj, fieldSpec{key: "default_provider", alias: "", required: false, nullable: true}, &x.DefaultProvider),
		decodeField(obj, fieldSpec{key: "custom_codex_providers", alias: "", required: false, nullable: false}, &x.CustomCodexProviders),
		decodeField(obj, fieldSpec{key: "default_codex_provider", alias: "", required: false, nullable: true}, &x.DefaultCodexProvider),
		decodeField(obj, fieldSpec{key: "custom_pi_providers", alias: "", required: false, nullable: false}, &x.CustomPiProviders),
		decodeField(obj, fieldSpec{key: "favorite_models", alias: "", required: false, nullable: false}, &x.FavoriteModels),
		decodeField(obj, fieldSpec{key: "favorite_package_scripts", alias: "", required: false, nullable: false}, &x.FavoritePackageScripts),
		decodeField(obj, fieldSpec{key: "favorite_base_branches", alias: "", required: false, nullable: false}, &x.FavoriteBaseBranches),
		decodeField(obj, fieldSpec{key: "favorite_magic_options", alias: "", required: false, nullable: false}, &x.FavoriteMagicOptions),
		decodeField(obj, fieldSpec{key: "fast_mode_models", alias: "", required: false, nullable: false}, &x.FastModeModels),
		decodeField(obj, fieldSpec{key: "opinionated_auto_update", alias: "", required: false, nullable: false}, &x.OpinionatedAutoUpdate),
		decodeField(obj, fieldSpec{key: "canvas_layout", alias: "", required: false, nullable: false}, &x.CanvasLayout),
		decodeField(obj, fieldSpec{key: "default_execution_mode", alias: "", required: false, nullable: false}, &x.DefaultExecutionMode),
		decodeField(obj, fieldSpec{key: "default_backend", alias: "", required: false, nullable: false}, &x.DefaultBackend),
		decodeField(obj, fieldSpec{key: "disabled_backends", alias: "", required: false, nullable: false}, &x.DisabledBackends),
		decodeField(obj, fieldSpec{key: "default_new_session_kind", alias: "", required: false, nullable: false}, &x.DefaultNewSessionKind),
		decodeField(obj, fieldSpec{key: "selected_codex_model", alias: "", required: false, nullable: false}, &x.SelectedCodexModel),
		decodeField(obj, fieldSpec{key: "selected_opencode_model", alias: "", required: false, nullable: false}, &x.SelectedOpencodeModel),
		decodeField(obj, fieldSpec{key: "selected_cursor_model", alias: "", required: false, nullable: false}, &x.SelectedCursorModel),
		decodeField(obj, fieldSpec{key: "selected_pi_model", alias: "", required: false, nullable: false}, &x.SelectedPiModel),
		decodeField(obj, fieldSpec{key: "selected_commandcode_model", alias: "", required: false, nullable: false}, &x.SelectedCommandcodeModel),
		decodeField(obj, fieldSpec{key: "selected_grok_model", alias: "", required: false, nullable: false}, &x.SelectedGrokModel),
		decodeField(obj, fieldSpec{key: "selected_kimi_model", alias: "", required: false, nullable: false}, &x.SelectedKimiModel),
		decodeField(obj, fieldSpec{key: "selected_devin_model", alias: "", required: false, nullable: false}, &x.SelectedDevinModel),
		decodeField(obj, fieldSpec{key: "selected_antigravity_model", alias: "selected_gemini_model", required: false, nullable: false}, &x.SelectedAntigravityModel),
		decodeField(obj, fieldSpec{key: "selected_muse_model", alias: "", required: false, nullable: false}, &x.SelectedMuseModel),
		decodeField(obj, fieldSpec{key: "selected_kiro_model", alias: "", required: false, nullable: false}, &x.SelectedKiroModel),
		decodeField(obj, fieldSpec{key: "selected_kiro_agent", alias: "", required: false, nullable: true}, &x.SelectedKiroAgent),
		decodeField(obj, fieldSpec{key: "selected_copilot_model", alias: "", required: false, nullable: false}, &x.SelectedCopilotModel),
		decodeField(obj, fieldSpec{key: "default_codex_reasoning_effort", alias: "", required: false, nullable: false}, &x.DefaultCodexReasoningEffort),
		decodeField(obj, fieldSpec{key: "default_codex_model_verbosity", alias: "", required: false, nullable: false}, &x.DefaultCodexModelVerbosity),
		decodeField(obj, fieldSpec{key: "default_grok_reasoning_effort", alias: "", required: false, nullable: false}, &x.DefaultGrokReasoningEffort),
		decodeField(obj, fieldSpec{key: "codex_goal_execution_mode", alias: "", required: false, nullable: false}, &x.CodexGoalExecutionMode),
		decodeField(obj, fieldSpec{key: "codex_auto_steer_enabled", alias: "", required: false, nullable: false}, &x.CodexAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "opencode_auto_steer_enabled", alias: "", required: false, nullable: false}, &x.OpencodeAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "claude_auto_steer_enabled", alias: "", required: false, nullable: false}, &x.ClaudeAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "cli_extra_args", alias: "", required: false, nullable: false}, &x.CLIExtraArgs),
		decodeField(obj, fieldSpec{key: "claude_auto_compact_window", alias: "", required: false, nullable: true}, &x.ClaudeAutoCompactWindow),
		decodeField(obj, fieldSpec{key: "codex_auto_compact_token_limit", alias: "", required: false, nullable: true}, &x.CodexAutoCompactTokenLimit),
		decodeField(obj, fieldSpec{key: "codex_max_agent_threads", alias: "", required: false, nullable: false}, &x.CodexMaxAgentThreads),
		decodeField(obj, fieldSpec{key: "claude_max_concurrent_subagents", alias: "", required: false, nullable: true}, &x.ClaudeMaxConcurrentSubagents),
		decodeField(obj, fieldSpec{key: "copilot_max_concurrent_subagents", alias: "", required: false, nullable: true}, &x.CopilotMaxConcurrentSubagents),
		decodeField(obj, fieldSpec{key: "opencode_auto_compact", alias: "", required: false, nullable: true}, &x.OpencodeAutoCompact),
		decodeField(obj, fieldSpec{key: "pi_auto_compact", alias: "", required: false, nullable: true}, &x.PiAutoCompact),
		decodeField(obj, fieldSpec{key: "pi_auto_steer_enabled", alias: "", required: false, nullable: false}, &x.PiAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "pi_agent_owns_policy", alias: "", required: false, nullable: false}, &x.PiAgentOwnsPolicy),
		decodeField(obj, fieldSpec{key: "grok_auto_steer_enabled", alias: "", required: false, nullable: false}, &x.GrokAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "kimi_auto_steer_enabled", alias: "", required: false, nullable: false}, &x.KimiAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "antigravity_auto_steer_enabled", alias: "gemini_auto_steer_enabled", required: false, nullable: false}, &x.AntigravityAutoSteerEnabled),
		decodeField(obj, fieldSpec{key: "build_model", alias: "", required: false, nullable: true}, &x.BuildModel),
		decodeField(obj, fieldSpec{key: "yolo_model", alias: "", required: false, nullable: true}, &x.YoloModel),
		decodeField(obj, fieldSpec{key: "build_backend", alias: "", required: false, nullable: true}, &x.BuildBackend),
		decodeField(obj, fieldSpec{key: "yolo_backend", alias: "", required: false, nullable: true}, &x.YoloBackend),
		decodeField(obj, fieldSpec{key: "build_thinking_level", alias: "", required: false, nullable: true}, &x.BuildThinkingLevel),
		decodeField(obj, fieldSpec{key: "yolo_thinking_level", alias: "", required: false, nullable: true}, &x.YoloThinkingLevel),
		decodeField(obj, fieldSpec{key: "build_effort_level", alias: "", required: false, nullable: true}, &x.BuildEffortLevel),
		decodeField(obj, fieldSpec{key: "yolo_effort_level", alias: "", required: false, nullable: true}, &x.YoloEffortLevel),
		decodeField(obj, fieldSpec{key: "parallel_review_mode", alias: "", required: false, nullable: false}, &x.ParallelReviewMode),
		decodeField(obj, fieldSpec{key: "parallel_review_backend", alias: "", required: false, nullable: true}, &x.ParallelReviewBackend),
		decodeField(obj, fieldSpec{key: "parallel_review_model", alias: "", required: false, nullable: true}, &x.ParallelReviewModel),
		decodeField(obj, fieldSpec{key: "parallel_review_effort_level", alias: "", required: false, nullable: true}, &x.ParallelReviewEffortLevel),
		decodeField(obj, fieldSpec{key: "linear_api_key", alias: "", required: false, nullable: true}, &x.LinearAPIKey),
		decodeField(obj, fieldSpec{key: "plane_api_key", alias: "", required: false, nullable: true}, &x.PlaneAPIKey),
		decodeField(obj, fieldSpec{key: "plane_workspace_slug", alias: "", required: false, nullable: true}, &x.PlaneWorkspaceSlug),
		decodeField(obj, fieldSpec{key: "plane_base_url", alias: "", required: false, nullable: true}, &x.PlaneBaseURL),
		decodeField(obj, fieldSpec{key: "orbit_api_token", alias: "", required: false, nullable: true}, &x.OrbitAPIToken),
		decodeField(obj, fieldSpec{key: "orbit_base_url", alias: "", required: false, nullable: true}, &x.OrbitBaseURL),
		decodeField(obj, fieldSpec{key: "sentry_auth_token", alias: "", required: false, nullable: true}, &x.SentryAuthToken),
		decodeField(obj, fieldSpec{key: "claude_cli_source", alias: "", required: false, nullable: false}, &x.ClaudeCLISource),
		decodeField(obj, fieldSpec{key: "codex_cli_source", alias: "", required: false, nullable: false}, &x.CodexCLISource),
		decodeField(obj, fieldSpec{key: "opencode_cli_source", alias: "", required: false, nullable: false}, &x.OpencodeCLISource),
		decodeField(obj, fieldSpec{key: "grok_cli_source", alias: "", required: false, nullable: false}, &x.GrokCLISource),
		decodeField(obj, fieldSpec{key: "kimi_cli_source", alias: "", required: false, nullable: false}, &x.KimiCLISource),
		decodeField(obj, fieldSpec{key: "devin_cli_source", alias: "", required: false, nullable: false}, &x.DevinCLISource),
		decodeField(obj, fieldSpec{key: "antigravity_cli_source", alias: "gemini_cli_source", required: false, nullable: false}, &x.AntigravityCLISource),
		decodeField(obj, fieldSpec{key: "muse_cli_source", alias: "", required: false, nullable: false}, &x.MuseCLISource),
		decodeField(obj, fieldSpec{key: "kiro_cli_source", alias: "", required: false, nullable: false}, &x.KiroCLISource),
		decodeField(obj, fieldSpec{key: "copilot_cli_source", alias: "", required: false, nullable: false}, &x.CopilotCLISource),
		decodeField(obj, fieldSpec{key: "gh_cli_source", alias: "", required: false, nullable: false}, &x.GHCLISource),
		decodeField(obj, fieldSpec{key: "glab_cli_source", alias: "", required: false, nullable: false}, &x.GlabCLISource),
		decodeField(obj, fieldSpec{key: "tea_cli_source", alias: "", required: false, nullable: false}, &x.TeaCLISource),
		decodeField(obj, fieldSpec{key: "wsl_mode_chosen", alias: "", required: false, nullable: false}, &x.WSLModeChosen),
		decodeField(obj, fieldSpec{key: "wsl_enabled", alias: "", required: false, nullable: false}, &x.WSLEnabled),
		decodeField(obj, fieldSpec{key: "wsl_distro", alias: "", required: false, nullable: false}, &x.WSLDistro),
		decodeField(obj, fieldSpec{key: "pi_cli_source", alias: "", required: false, nullable: false}, &x.PiCLISource),
		decodeField(obj, fieldSpec{key: "commandcode_cli_source", alias: "", required: false, nullable: false}, &x.CommandcodeCLISource),
		decodeField(obj, fieldSpec{key: "coderabbit_cli_source", alias: "", required: false, nullable: false}, &x.CoderabbitCLISource),
		decodeField(obj, fieldSpec{key: "window_vibrancy", alias: "", required: false, nullable: false}, &x.WindowVibrancy),
		decodeField(obj, fieldSpec{key: "finished_session_animation_enabled", alias: "", required: false, nullable: false}, &x.FinishedSessionAnimationEnabled),
		decodeField(obj, fieldSpec{key: "terminal_background", alias: "", required: false, nullable: false}, &x.TerminalBackground),
		decodeField(obj, fieldSpec{key: "terminal_background_custom", alias: "", required: false, nullable: true}, &x.TerminalBackgroundCustom),
		decodeField(obj, fieldSpec{key: "auto_update_ai_backends", alias: "", required: false, nullable: false}, &x.AutoUpdateAIBackends),
		decodeField(obj, fieldSpec{key: "jean_mcp_enabled", alias: "", required: false, nullable: false}, &x.JeanMCPEnabled),
		decodeField(obj, fieldSpec{key: "jean_mcp_max_depth", alias: "", required: false, nullable: false}, &x.JeanMCPMaxDepth),
		decodeField(obj, fieldSpec{key: "jean_mcp_rate_limit_per_minute", alias: "", required: false, nullable: false}, &x.JeanMCPRateLimitPerMinute),
		decodeField(obj, fieldSpec{key: "commandcode_max_turns", alias: "", required: false, nullable: false}, &x.CommandcodeMaxTurns),
		decodeField(obj, fieldSpec{key: "agent_browser_enabled", alias: "", required: false, nullable: false}, &x.AgentBrowserEnabled),
		decodeField(obj, fieldSpec{key: "browser_default_host", alias: "", required: false, nullable: true}, &x.BrowserDefaultHost),
	)
}

type CustomCliProfile struct {
	Name             string `json:"name"`
	SettingsJSON     string `json:"settings_json"`
	FilePath         string `json:"-"`
	SupportsThinking *bool  `json:"supports_thinking"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *CustomCliProfile) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "CustomCliProfile")
	if err != nil {
		return err
	}
	*x = CustomCliProfile{
		SettingsJSON:     "",
		FilePath:         "",
		SupportsThinking: nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "name", alias: "", required: true, nullable: false}, &x.Name),
		decodeField(obj, fieldSpec{key: "settings_json", alias: "", required: false, nullable: false}, &x.SettingsJSON),
		decodeField(obj, fieldSpec{key: "file_path", alias: "", required: false, nullable: false}, &x.FilePath),
		decodeField(obj, fieldSpec{key: "supports_thinking", alias: "", required: false, nullable: true}, &x.SupportsThinking),
	)
}

type CodexProviderProfile struct {
	Name       string  `json:"name"`
	ProviderID string  `json:"provider_id"`
	BaseURL    string  `json:"base_url"`
	EnvKey     string  `json:"env_key"`
	WireAPI    *string `json:"wire_api,omitempty"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *CodexProviderProfile) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "CodexProviderProfile")
	if err != nil {
		return err
	}
	*x = CodexProviderProfile{
		WireAPI: nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "name", alias: "", required: true, nullable: false}, &x.Name),
		decodeField(obj, fieldSpec{key: "provider_id", alias: "", required: true, nullable: false}, &x.ProviderID),
		decodeField(obj, fieldSpec{key: "base_url", alias: "", required: true, nullable: false}, &x.BaseURL),
		decodeField(obj, fieldSpec{key: "env_key", alias: "", required: true, nullable: false}, &x.EnvKey),
		decodeField(obj, fieldSpec{key: "wire_api", alias: "", required: false, nullable: true}, &x.WireAPI),
	)
}

type PiProviderProfile struct {
	Name      string            `json:"name"`
	BaseURL   string            `json:"base_url"`
	API       string            `json:"api"`
	APIKeyEnv *string           `json:"api_key_env,omitempty"`
	Models    []PiProviderModel `json:"models"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PiProviderProfile) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PiProviderProfile")
	if err != nil {
		return err
	}
	*x = PiProviderProfile{
		APIKeyEnv: nil,
		Models:    []PiProviderModel{},
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "name", alias: "", required: true, nullable: false}, &x.Name),
		decodeField(obj, fieldSpec{key: "base_url", alias: "", required: true, nullable: false}, &x.BaseURL),
		decodeField(obj, fieldSpec{key: "api", alias: "", required: true, nullable: false}, &x.API),
		decodeField(obj, fieldSpec{key: "api_key_env", alias: "", required: false, nullable: true}, &x.APIKeyEnv),
		decodeField(obj, fieldSpec{key: "models", alias: "", required: false, nullable: false}, &x.Models),
	)
}

type PiProviderModel struct {
	ID   string  `json:"id"`
	Name *string `json:"name,omitempty"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PiProviderModel) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PiProviderModel")
	if err != nil {
		return err
	}
	*x = PiProviderModel{
		Name: nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "name", alias: "", required: false, nullable: true}, &x.Name),
	)
}

type MagicPrompts struct {
	InvestigateIssue         *string `json:"investigate_issue"`
	InvestigatePR            *string `json:"investigate_pr"`
	PRContent                *string `json:"pr_content"`
	CommitMessage            *string `json:"commit_message"`
	CodeReview               *string `json:"code_review"`
	FinalReview              *string `json:"final_review"`
	ContextSummary           *string `json:"context_summary"`
	ResolveConflicts         *string `json:"resolve_conflicts"`
	InvestigateWorkflowRun   *string `json:"investigate_workflow_run"`
	ReleaseNotes             *string `json:"release_notes"`
	SessionNaming            *string `json:"session_naming"`
	ParallelExecution        *string `json:"parallel_execution"`
	GlobalSystemPrompt       *string `json:"global_system_prompt"`
	ServerSystemPrompt       *string `json:"server_system_prompt"`
	ProviderSwitchHandoff    *string `json:"provider_switch_handoff"`
	InvestigateSecurityAlert *string `json:"investigate_security_alert"`
	InvestigateAdvisory      *string `json:"investigate_advisory"`
	InvestigateLinearIssue   *string `json:"investigate_linear_issue"`
	InvestigateSentryIssue   *string `json:"investigate_sentry_issue"`
	InvestigateOrbitTask     *string `json:"investigate_orbit_task"`
	ReviewComments           *string `json:"review_comments"`
	PreReleaseReview         *string `json:"pre_release_review"`
}

// defaultMagicPrompts returns the default MagicPrompts.
func defaultMagicPrompts() MagicPrompts {
	return MagicPrompts{
		InvestigateIssue:         nil,
		InvestigatePR:            nil,
		PRContent:                nil,
		CommitMessage:            nil,
		CodeReview:               nil,
		FinalReview:              nil,
		ContextSummary:           nil,
		ResolveConflicts:         nil,
		InvestigateWorkflowRun:   nil,
		ReleaseNotes:             nil,
		SessionNaming:            nil,
		ParallelExecution:        nil,
		GlobalSystemPrompt:       nil,
		ServerSystemPrompt:       nil,
		ProviderSwitchHandoff:    nil,
		InvestigateSecurityAlert: nil,
		InvestigateAdvisory:      nil,
		InvestigateLinearIssue:   nil,
		InvestigateSentryIssue:   nil,
		InvestigateOrbitTask:     nil,
		ReviewComments:           nil,
		PreReleaseReview:         nil,
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicPrompts) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPrompts")
	if err != nil {
		return err
	}
	*x = MagicPrompts{
		InvestigateIssue:         nil,
		InvestigatePR:            nil,
		PRContent:                nil,
		CommitMessage:            nil,
		CodeReview:               nil,
		FinalReview:              nil,
		ContextSummary:           nil,
		ResolveConflicts:         nil,
		InvestigateWorkflowRun:   nil,
		ReleaseNotes:             nil,
		SessionNaming:            nil,
		ParallelExecution:        nil,
		GlobalSystemPrompt:       nil,
		ServerSystemPrompt:       nil,
		ProviderSwitchHandoff:    nil,
		InvestigateSecurityAlert: nil,
		InvestigateAdvisory:      nil,
		InvestigateLinearIssue:   nil,
		InvestigateSentryIssue:   nil,
		InvestigateOrbitTask:     nil,
		ReviewComments:           nil,
		PreReleaseReview:         nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue", alias: "", required: false, nullable: true}, &x.InvestigateIssue),
		decodeField(obj, fieldSpec{key: "investigate_pr", alias: "", required: false, nullable: true}, &x.InvestigatePR),
		decodeField(obj, fieldSpec{key: "pr_content", alias: "", required: false, nullable: true}, &x.PRContent),
		decodeField(obj, fieldSpec{key: "commit_message", alias: "", required: false, nullable: true}, &x.CommitMessage),
		decodeField(obj, fieldSpec{key: "code_review", alias: "", required: false, nullable: true}, &x.CodeReview),
		decodeField(obj, fieldSpec{key: "final_review", alias: "", required: false, nullable: true}, &x.FinalReview),
		decodeField(obj, fieldSpec{key: "context_summary", alias: "", required: false, nullable: true}, &x.ContextSummary),
		decodeField(obj, fieldSpec{key: "resolve_conflicts", alias: "", required: false, nullable: true}, &x.ResolveConflicts),
		decodeField(obj, fieldSpec{key: "investigate_workflow_run", alias: "", required: false, nullable: true}, &x.InvestigateWorkflowRun),
		decodeField(obj, fieldSpec{key: "release_notes", alias: "", required: false, nullable: true}, &x.ReleaseNotes),
		decodeField(obj, fieldSpec{key: "session_naming", alias: "", required: false, nullable: true}, &x.SessionNaming),
		decodeField(obj, fieldSpec{key: "parallel_execution", alias: "", required: false, nullable: true}, &x.ParallelExecution),
		decodeField(obj, fieldSpec{key: "global_system_prompt", alias: "", required: false, nullable: true}, &x.GlobalSystemPrompt),
		decodeField(obj, fieldSpec{key: "server_system_prompt", alias: "", required: false, nullable: true}, &x.ServerSystemPrompt),
		decodeField(obj, fieldSpec{key: "provider_switch_handoff", alias: "", required: false, nullable: true}, &x.ProviderSwitchHandoff),
		decodeField(obj, fieldSpec{key: "investigate_security_alert", alias: "", required: false, nullable: true}, &x.InvestigateSecurityAlert),
		decodeField(obj, fieldSpec{key: "investigate_advisory", alias: "", required: false, nullable: true}, &x.InvestigateAdvisory),
		decodeField(obj, fieldSpec{key: "investigate_linear_issue", alias: "", required: false, nullable: true}, &x.InvestigateLinearIssue),
		decodeField(obj, fieldSpec{key: "investigate_sentry_issue", alias: "", required: false, nullable: true}, &x.InvestigateSentryIssue),
		decodeField(obj, fieldSpec{key: "investigate_orbit_task", alias: "", required: false, nullable: true}, &x.InvestigateOrbitTask),
		decodeField(obj, fieldSpec{key: "review_comments", alias: "", required: false, nullable: true}, &x.ReviewComments),
		decodeField(obj, fieldSpec{key: "pre_release_review", alias: "", required: false, nullable: true}, &x.PreReleaseReview),
	)
}

type MagicPromptModels struct {
	InvestigateIssueModel         string `json:"investigate_issue_model"`
	InvestigatePRModel            string `json:"investigate_pr_model"`
	InvestigateWorkflowRunModel   string `json:"investigate_workflow_run_model"`
	PRContentModel                string `json:"pr_content_model"`
	CommitMessageModel            string `json:"commit_message_model"`
	CodeReviewModel               string `json:"code_review_model"`
	FinalReviewModel              string `json:"final_review_model"`
	ContextSummaryModel           string `json:"context_summary_model"`
	ResolveConflictsModel         string `json:"resolve_conflicts_model"`
	ReleaseNotesModel             string `json:"release_notes_model"`
	SessionNamingModel            string `json:"session_naming_model"`
	InvestigateSecurityAlertModel string `json:"investigate_security_alert_model"`
	InvestigateAdvisoryModel      string `json:"investigate_advisory_model"`
	InvestigateLinearIssueModel   string `json:"investigate_linear_issue_model"`
	InvestigateSentryIssueModel   string `json:"investigate_sentry_issue_model"`
	InvestigateOrbitTaskModel     string `json:"investigate_orbit_task_model"`
	ReviewCommentsModel           string `json:"review_comments_model"`
	ParallelExecutionModel        string `json:"parallel_execution_model"`
}

// defaultMagicPromptModels returns the default MagicPromptModels.
func defaultMagicPromptModels() MagicPromptModels {
	return MagicPromptModels{
		InvestigateIssueModel:         "claude-opus-5-5",
		InvestigatePRModel:            "claude-opus-5-5",
		InvestigateWorkflowRunModel:   "claude-opus-5-5",
		PRContentModel:                "sonnet",
		CommitMessageModel:            "sonnet",
		CodeReviewModel:               "claude-opus-5-5",
		FinalReviewModel:              "claude-opus-5-5",
		ContextSummaryModel:           "claude-opus-5-5",
		ResolveConflictsModel:         "claude-opus-5-5",
		ReleaseNotesModel:             "sonnet",
		SessionNamingModel:            "sonnet",
		InvestigateSecurityAlertModel: "claude-opus-5-5",
		InvestigateAdvisoryModel:      "claude-opus-5-5",
		InvestigateLinearIssueModel:   "claude-opus-5-5",
		InvestigateSentryIssueModel:   "claude-opus-5-5",
		InvestigateOrbitTaskModel:     "claude-opus-5-5",
		ReviewCommentsModel:           "claude-opus-5-5",
		ParallelExecutionModel:        "claude-opus-5-5",
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicPromptModels) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPromptModels")
	if err != nil {
		return err
	}
	*x = MagicPromptModels{
		InvestigateIssueModel:         "claude-opus-5-5",
		InvestigatePRModel:            "claude-opus-5-5",
		InvestigateWorkflowRunModel:   "claude-opus-5-5",
		PRContentModel:                "sonnet",
		CommitMessageModel:            "sonnet",
		CodeReviewModel:               "claude-opus-5-5",
		FinalReviewModel:              "claude-opus-5-5",
		ContextSummaryModel:           "claude-opus-5-5",
		ResolveConflictsModel:         "claude-opus-5-5",
		ReleaseNotesModel:             "sonnet",
		SessionNamingModel:            "sonnet",
		InvestigateSecurityAlertModel: "claude-opus-5-5",
		InvestigateAdvisoryModel:      "claude-opus-5-5",
		InvestigateLinearIssueModel:   "claude-opus-5-5",
		InvestigateSentryIssueModel:   "claude-opus-5-5",
		InvestigateOrbitTaskModel:     "claude-opus-5-5",
		ReviewCommentsModel:           "claude-opus-5-5",
		ParallelExecutionModel:        "claude-opus-5-5",
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue_model", alias: "", required: false, nullable: false}, &x.InvestigateIssueModel),
		decodeField(obj, fieldSpec{key: "investigate_pr_model", alias: "", required: false, nullable: false}, &x.InvestigatePRModel),
		decodeField(obj, fieldSpec{key: "investigate_workflow_run_model", alias: "", required: false, nullable: false}, &x.InvestigateWorkflowRunModel),
		decodeField(obj, fieldSpec{key: "pr_content_model", alias: "", required: false, nullable: false}, &x.PRContentModel),
		decodeField(obj, fieldSpec{key: "commit_message_model", alias: "", required: false, nullable: false}, &x.CommitMessageModel),
		decodeField(obj, fieldSpec{key: "code_review_model", alias: "", required: false, nullable: false}, &x.CodeReviewModel),
		decodeField(obj, fieldSpec{key: "final_review_model", alias: "", required: false, nullable: false}, &x.FinalReviewModel),
		decodeField(obj, fieldSpec{key: "context_summary_model", alias: "", required: false, nullable: false}, &x.ContextSummaryModel),
		decodeField(obj, fieldSpec{key: "resolve_conflicts_model", alias: "", required: false, nullable: false}, &x.ResolveConflictsModel),
		decodeField(obj, fieldSpec{key: "release_notes_model", alias: "", required: false, nullable: false}, &x.ReleaseNotesModel),
		decodeField(obj, fieldSpec{key: "session_naming_model", alias: "", required: false, nullable: false}, &x.SessionNamingModel),
		decodeField(obj, fieldSpec{key: "investigate_security_alert_model", alias: "", required: false, nullable: false}, &x.InvestigateSecurityAlertModel),
		decodeField(obj, fieldSpec{key: "investigate_advisory_model", alias: "", required: false, nullable: false}, &x.InvestigateAdvisoryModel),
		decodeField(obj, fieldSpec{key: "investigate_linear_issue_model", alias: "", required: false, nullable: false}, &x.InvestigateLinearIssueModel),
		decodeField(obj, fieldSpec{key: "investigate_sentry_issue_model", alias: "", required: false, nullable: false}, &x.InvestigateSentryIssueModel),
		decodeField(obj, fieldSpec{key: "investigate_orbit_task_model", alias: "", required: false, nullable: false}, &x.InvestigateOrbitTaskModel),
		decodeField(obj, fieldSpec{key: "review_comments_model", alias: "", required: false, nullable: false}, &x.ReviewCommentsModel),
		decodeField(obj, fieldSpec{key: "parallel_execution_model", alias: "", required: false, nullable: false}, &x.ParallelExecutionModel),
	)
}

type MagicCodeReviewConfig struct {
	Backend         string  `json:"backend"`
	Model           string  `json:"model"`
	ReasoningEffort *string `json:"reasoning_effort"`
	FixMode         string  `json:"fix_mode"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicCodeReviewConfig) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicCodeReviewConfig")
	if err != nil {
		return err
	}
	*x = MagicCodeReviewConfig{
		ReasoningEffort: nil,
		FixMode:         "plan",
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "backend", alias: "", required: true, nullable: false}, &x.Backend),
		decodeField(obj, fieldSpec{key: "model", alias: "", required: true, nullable: false}, &x.Model),
		decodeField(obj, fieldSpec{key: "reasoning_effort", alias: "", required: false, nullable: true}, &x.ReasoningEffort),
		decodeField(obj, fieldSpec{key: "fix_mode", alias: "", required: false, nullable: false}, &x.FixMode),
	)
}

type MagicPromptProviders struct {
	InvestigateIssueProvider         *string `json:"investigate_issue_provider"`
	InvestigatePRProvider            *string `json:"investigate_pr_provider"`
	InvestigateWorkflowRunProvider   *string `json:"investigate_workflow_run_provider"`
	PRContentProvider                *string `json:"pr_content_provider"`
	CommitMessageProvider            *string `json:"commit_message_provider"`
	CodeReviewProvider               *string `json:"code_review_provider"`
	FinalReviewProvider              *string `json:"final_review_provider"`
	ContextSummaryProvider           *string `json:"context_summary_provider"`
	ResolveConflictsProvider         *string `json:"resolve_conflicts_provider"`
	ReleaseNotesProvider             *string `json:"release_notes_provider"`
	SessionNamingProvider            *string `json:"session_naming_provider"`
	InvestigateSecurityAlertProvider *string `json:"investigate_security_alert_provider"`
	InvestigateAdvisoryProvider      *string `json:"investigate_advisory_provider"`
	InvestigateLinearIssueProvider   *string `json:"investigate_linear_issue_provider"`
	InvestigateSentryIssueProvider   *string `json:"investigate_sentry_issue_provider"`
	InvestigateOrbitTaskProvider     *string `json:"investigate_orbit_task_provider"`
	ReviewCommentsProvider           *string `json:"review_comments_provider"`
}

// defaultMagicPromptProviders returns the default MagicPromptProviders.
func defaultMagicPromptProviders() MagicPromptProviders {
	return MagicPromptProviders{
		InvestigateIssueProvider:         nil,
		InvestigatePRProvider:            nil,
		InvestigateWorkflowRunProvider:   nil,
		PRContentProvider:                nil,
		CommitMessageProvider:            nil,
		CodeReviewProvider:               nil,
		FinalReviewProvider:              nil,
		ContextSummaryProvider:           nil,
		ResolveConflictsProvider:         nil,
		ReleaseNotesProvider:             nil,
		SessionNamingProvider:            nil,
		InvestigateSecurityAlertProvider: nil,
		InvestigateAdvisoryProvider:      nil,
		InvestigateLinearIssueProvider:   nil,
		InvestigateSentryIssueProvider:   nil,
		InvestigateOrbitTaskProvider:     nil,
		ReviewCommentsProvider:           nil,
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicPromptProviders) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPromptProviders")
	if err != nil {
		return err
	}
	*x = MagicPromptProviders{
		InvestigateIssueProvider:         nil,
		InvestigatePRProvider:            nil,
		InvestigateWorkflowRunProvider:   nil,
		PRContentProvider:                nil,
		CommitMessageProvider:            nil,
		CodeReviewProvider:               nil,
		FinalReviewProvider:              nil,
		ContextSummaryProvider:           nil,
		ResolveConflictsProvider:         nil,
		ReleaseNotesProvider:             nil,
		SessionNamingProvider:            nil,
		InvestigateSecurityAlertProvider: nil,
		InvestigateAdvisoryProvider:      nil,
		InvestigateLinearIssueProvider:   nil,
		InvestigateSentryIssueProvider:   nil,
		InvestigateOrbitTaskProvider:     nil,
		ReviewCommentsProvider:           nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue_provider", alias: "", required: false, nullable: true}, &x.InvestigateIssueProvider),
		decodeField(obj, fieldSpec{key: "investigate_pr_provider", alias: "", required: false, nullable: true}, &x.InvestigatePRProvider),
		decodeField(obj, fieldSpec{key: "investigate_workflow_run_provider", alias: "", required: false, nullable: true}, &x.InvestigateWorkflowRunProvider),
		decodeField(obj, fieldSpec{key: "pr_content_provider", alias: "", required: false, nullable: true}, &x.PRContentProvider),
		decodeField(obj, fieldSpec{key: "commit_message_provider", alias: "", required: false, nullable: true}, &x.CommitMessageProvider),
		decodeField(obj, fieldSpec{key: "code_review_provider", alias: "", required: false, nullable: true}, &x.CodeReviewProvider),
		decodeField(obj, fieldSpec{key: "final_review_provider", alias: "", required: false, nullable: true}, &x.FinalReviewProvider),
		decodeField(obj, fieldSpec{key: "context_summary_provider", alias: "", required: false, nullable: true}, &x.ContextSummaryProvider),
		decodeField(obj, fieldSpec{key: "resolve_conflicts_provider", alias: "", required: false, nullable: true}, &x.ResolveConflictsProvider),
		decodeField(obj, fieldSpec{key: "release_notes_provider", alias: "", required: false, nullable: true}, &x.ReleaseNotesProvider),
		decodeField(obj, fieldSpec{key: "session_naming_provider", alias: "", required: false, nullable: true}, &x.SessionNamingProvider),
		decodeField(obj, fieldSpec{key: "investigate_security_alert_provider", alias: "", required: false, nullable: true}, &x.InvestigateSecurityAlertProvider),
		decodeField(obj, fieldSpec{key: "investigate_advisory_provider", alias: "", required: false, nullable: true}, &x.InvestigateAdvisoryProvider),
		decodeField(obj, fieldSpec{key: "investigate_linear_issue_provider", alias: "", required: false, nullable: true}, &x.InvestigateLinearIssueProvider),
		decodeField(obj, fieldSpec{key: "investigate_sentry_issue_provider", alias: "", required: false, nullable: true}, &x.InvestigateSentryIssueProvider),
		decodeField(obj, fieldSpec{key: "investigate_orbit_task_provider", alias: "", required: false, nullable: true}, &x.InvestigateOrbitTaskProvider),
		decodeField(obj, fieldSpec{key: "review_comments_provider", alias: "", required: false, nullable: true}, &x.ReviewCommentsProvider),
	)
}

type MagicPromptBackends struct {
	InvestigateIssueBackend         *string `json:"investigate_issue_backend"`
	InvestigatePRBackend            *string `json:"investigate_pr_backend"`
	InvestigateWorkflowRunBackend   *string `json:"investigate_workflow_run_backend"`
	PRContentBackend                *string `json:"pr_content_backend"`
	CommitMessageBackend            *string `json:"commit_message_backend"`
	CodeReviewBackend               *string `json:"code_review_backend"`
	FinalReviewBackend              *string `json:"final_review_backend"`
	ContextSummaryBackend           *string `json:"context_summary_backend"`
	ResolveConflictsBackend         *string `json:"resolve_conflicts_backend"`
	ReleaseNotesBackend             *string `json:"release_notes_backend"`
	SessionNamingBackend            *string `json:"session_naming_backend"`
	InvestigateSecurityAlertBackend *string `json:"investigate_security_alert_backend"`
	InvestigateAdvisoryBackend      *string `json:"investigate_advisory_backend"`
	InvestigateLinearIssueBackend   *string `json:"investigate_linear_issue_backend"`
	InvestigateSentryIssueBackend   *string `json:"investigate_sentry_issue_backend"`
	InvestigateOrbitTaskBackend     *string `json:"investigate_orbit_task_backend"`
	ReviewCommentsBackend           *string `json:"review_comments_backend"`
	ParallelExecutionBackend        *string `json:"parallel_execution_backend"`
}

// defaultMagicPromptBackends returns the default MagicPromptBackends.
func defaultMagicPromptBackends() MagicPromptBackends {
	return MagicPromptBackends{
		InvestigateIssueBackend:         nil,
		InvestigatePRBackend:            nil,
		InvestigateWorkflowRunBackend:   nil,
		PRContentBackend:                nil,
		CommitMessageBackend:            nil,
		CodeReviewBackend:               nil,
		FinalReviewBackend:              nil,
		ContextSummaryBackend:           nil,
		ResolveConflictsBackend:         nil,
		ReleaseNotesBackend:             nil,
		SessionNamingBackend:            nil,
		InvestigateSecurityAlertBackend: nil,
		InvestigateAdvisoryBackend:      nil,
		InvestigateLinearIssueBackend:   nil,
		InvestigateSentryIssueBackend:   nil,
		InvestigateOrbitTaskBackend:     nil,
		ReviewCommentsBackend:           nil,
		ParallelExecutionBackend:        nil,
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicPromptBackends) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPromptBackends")
	if err != nil {
		return err
	}
	*x = MagicPromptBackends{
		InvestigateIssueBackend:         nil,
		InvestigatePRBackend:            nil,
		InvestigateWorkflowRunBackend:   nil,
		PRContentBackend:                nil,
		CommitMessageBackend:            nil,
		CodeReviewBackend:               nil,
		FinalReviewBackend:              nil,
		ContextSummaryBackend:           nil,
		ResolveConflictsBackend:         nil,
		ReleaseNotesBackend:             nil,
		SessionNamingBackend:            nil,
		InvestigateSecurityAlertBackend: nil,
		InvestigateAdvisoryBackend:      nil,
		InvestigateLinearIssueBackend:   nil,
		InvestigateSentryIssueBackend:   nil,
		InvestigateOrbitTaskBackend:     nil,
		ReviewCommentsBackend:           nil,
		ParallelExecutionBackend:        nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue_backend", alias: "", required: false, nullable: true}, &x.InvestigateIssueBackend),
		decodeField(obj, fieldSpec{key: "investigate_pr_backend", alias: "", required: false, nullable: true}, &x.InvestigatePRBackend),
		decodeField(obj, fieldSpec{key: "investigate_workflow_run_backend", alias: "", required: false, nullable: true}, &x.InvestigateWorkflowRunBackend),
		decodeField(obj, fieldSpec{key: "pr_content_backend", alias: "", required: false, nullable: true}, &x.PRContentBackend),
		decodeField(obj, fieldSpec{key: "commit_message_backend", alias: "", required: false, nullable: true}, &x.CommitMessageBackend),
		decodeField(obj, fieldSpec{key: "code_review_backend", alias: "", required: false, nullable: true}, &x.CodeReviewBackend),
		decodeField(obj, fieldSpec{key: "final_review_backend", alias: "", required: false, nullable: true}, &x.FinalReviewBackend),
		decodeField(obj, fieldSpec{key: "context_summary_backend", alias: "", required: false, nullable: true}, &x.ContextSummaryBackend),
		decodeField(obj, fieldSpec{key: "resolve_conflicts_backend", alias: "", required: false, nullable: true}, &x.ResolveConflictsBackend),
		decodeField(obj, fieldSpec{key: "release_notes_backend", alias: "", required: false, nullable: true}, &x.ReleaseNotesBackend),
		decodeField(obj, fieldSpec{key: "session_naming_backend", alias: "", required: false, nullable: true}, &x.SessionNamingBackend),
		decodeField(obj, fieldSpec{key: "investigate_security_alert_backend", alias: "", required: false, nullable: true}, &x.InvestigateSecurityAlertBackend),
		decodeField(obj, fieldSpec{key: "investigate_advisory_backend", alias: "", required: false, nullable: true}, &x.InvestigateAdvisoryBackend),
		decodeField(obj, fieldSpec{key: "investigate_linear_issue_backend", alias: "", required: false, nullable: true}, &x.InvestigateLinearIssueBackend),
		decodeField(obj, fieldSpec{key: "investigate_sentry_issue_backend", alias: "", required: false, nullable: true}, &x.InvestigateSentryIssueBackend),
		decodeField(obj, fieldSpec{key: "investigate_orbit_task_backend", alias: "", required: false, nullable: true}, &x.InvestigateOrbitTaskBackend),
		decodeField(obj, fieldSpec{key: "review_comments_backend", alias: "", required: false, nullable: true}, &x.ReviewCommentsBackend),
		decodeField(obj, fieldSpec{key: "parallel_execution_backend", alias: "", required: false, nullable: true}, &x.ParallelExecutionBackend),
	)
}

type MagicPromptReasoningEfforts struct {
	InvestigateIssueEffort         *string `json:"investigate_issue_effort"`
	InvestigatePREffort            *string `json:"investigate_pr_effort"`
	InvestigateWorkflowRunEffort   *string `json:"investigate_workflow_run_effort"`
	PRContentEffort                *string `json:"pr_content_effort"`
	CommitMessageEffort            *string `json:"commit_message_effort"`
	CodeReviewEffort               *string `json:"code_review_effort"`
	FinalReviewEffort              *string `json:"final_review_effort"`
	ContextSummaryEffort           *string `json:"context_summary_effort"`
	ResolveConflictsEffort         *string `json:"resolve_conflicts_effort"`
	ReleaseNotesEffort             *string `json:"release_notes_effort"`
	SessionNamingEffort            *string `json:"session_naming_effort"`
	InvestigateSecurityAlertEffort *string `json:"investigate_security_alert_effort"`
	InvestigateAdvisoryEffort      *string `json:"investigate_advisory_effort"`
	InvestigateLinearIssueEffort   *string `json:"investigate_linear_issue_effort"`
	InvestigateSentryIssueEffort   *string `json:"investigate_sentry_issue_effort"`
	InvestigateOrbitTaskEffort     *string `json:"investigate_orbit_task_effort"`
	ReviewCommentsEffort           *string `json:"review_comments_effort"`
	ParallelExecutionEffort        *string `json:"parallel_execution_effort"`
}

// defaultMagicPromptReasoningEfforts returns the default MagicPromptReasoningEfforts.
func defaultMagicPromptReasoningEfforts() MagicPromptReasoningEfforts {
	return MagicPromptReasoningEfforts{
		InvestigateIssueEffort:         nil,
		InvestigatePREffort:            nil,
		InvestigateWorkflowRunEffort:   nil,
		PRContentEffort:                nil,
		CommitMessageEffort:            nil,
		CodeReviewEffort:               nil,
		FinalReviewEffort:              nil,
		ContextSummaryEffort:           nil,
		ResolveConflictsEffort:         nil,
		ReleaseNotesEffort:             nil,
		SessionNamingEffort:            nil,
		InvestigateSecurityAlertEffort: nil,
		InvestigateAdvisoryEffort:      nil,
		InvestigateLinearIssueEffort:   nil,
		InvestigateSentryIssueEffort:   nil,
		InvestigateOrbitTaskEffort:     nil,
		ReviewCommentsEffort:           nil,
		ParallelExecutionEffort:        nil,
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicPromptReasoningEfforts) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPromptReasoningEfforts")
	if err != nil {
		return err
	}
	*x = MagicPromptReasoningEfforts{
		InvestigateIssueEffort:         nil,
		InvestigatePREffort:            nil,
		InvestigateWorkflowRunEffort:   nil,
		PRContentEffort:                nil,
		CommitMessageEffort:            nil,
		CodeReviewEffort:               nil,
		FinalReviewEffort:              nil,
		ContextSummaryEffort:           nil,
		ResolveConflictsEffort:         nil,
		ReleaseNotesEffort:             nil,
		SessionNamingEffort:            nil,
		InvestigateSecurityAlertEffort: nil,
		InvestigateAdvisoryEffort:      nil,
		InvestigateLinearIssueEffort:   nil,
		InvestigateSentryIssueEffort:   nil,
		InvestigateOrbitTaskEffort:     nil,
		ReviewCommentsEffort:           nil,
		ParallelExecutionEffort:        nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue_effort", alias: "", required: false, nullable: true}, &x.InvestigateIssueEffort),
		decodeField(obj, fieldSpec{key: "investigate_pr_effort", alias: "", required: false, nullable: true}, &x.InvestigatePREffort),
		decodeField(obj, fieldSpec{key: "investigate_workflow_run_effort", alias: "", required: false, nullable: true}, &x.InvestigateWorkflowRunEffort),
		decodeField(obj, fieldSpec{key: "pr_content_effort", alias: "", required: false, nullable: true}, &x.PRContentEffort),
		decodeField(obj, fieldSpec{key: "commit_message_effort", alias: "", required: false, nullable: true}, &x.CommitMessageEffort),
		decodeField(obj, fieldSpec{key: "code_review_effort", alias: "", required: false, nullable: true}, &x.CodeReviewEffort),
		decodeField(obj, fieldSpec{key: "final_review_effort", alias: "", required: false, nullable: true}, &x.FinalReviewEffort),
		decodeField(obj, fieldSpec{key: "context_summary_effort", alias: "", required: false, nullable: true}, &x.ContextSummaryEffort),
		decodeField(obj, fieldSpec{key: "resolve_conflicts_effort", alias: "", required: false, nullable: true}, &x.ResolveConflictsEffort),
		decodeField(obj, fieldSpec{key: "release_notes_effort", alias: "", required: false, nullable: true}, &x.ReleaseNotesEffort),
		decodeField(obj, fieldSpec{key: "session_naming_effort", alias: "", required: false, nullable: true}, &x.SessionNamingEffort),
		decodeField(obj, fieldSpec{key: "investigate_security_alert_effort", alias: "", required: false, nullable: true}, &x.InvestigateSecurityAlertEffort),
		decodeField(obj, fieldSpec{key: "investigate_advisory_effort", alias: "", required: false, nullable: true}, &x.InvestigateAdvisoryEffort),
		decodeField(obj, fieldSpec{key: "investigate_linear_issue_effort", alias: "", required: false, nullable: true}, &x.InvestigateLinearIssueEffort),
		decodeField(obj, fieldSpec{key: "investigate_sentry_issue_effort", alias: "", required: false, nullable: true}, &x.InvestigateSentryIssueEffort),
		decodeField(obj, fieldSpec{key: "investigate_orbit_task_effort", alias: "", required: false, nullable: true}, &x.InvestigateOrbitTaskEffort),
		decodeField(obj, fieldSpec{key: "review_comments_effort", alias: "", required: false, nullable: true}, &x.ReviewCommentsEffort),
		decodeField(obj, fieldSpec{key: "parallel_execution_effort", alias: "", required: false, nullable: true}, &x.ParallelExecutionEffort),
	)
}

type MagicPromptModes struct {
	InvestigateIssueMode         string `json:"investigate_issue_mode"`
	InvestigatePRMode            string `json:"investigate_pr_mode"`
	InvestigateWorkflowRunMode   string `json:"investigate_workflow_run_mode"`
	InvestigateSecurityAlertMode string `json:"investigate_security_alert_mode"`
	InvestigateAdvisoryMode      string `json:"investigate_advisory_mode"`
	InvestigateLinearIssueMode   string `json:"investigate_linear_issue_mode"`
	InvestigateSentryIssueMode   string `json:"investigate_sentry_issue_mode"`
	InvestigateOrbitTaskMode     string `json:"investigate_orbit_task_mode"`
	CodeReviewFixMode            string `json:"code_review_fix_mode"`
	ReviewCommentsMode           string `json:"review_comments_mode"`
	FinalReviewMode              string `json:"final_review_mode"`
	ResolveConflictsMode         string `json:"resolve_conflicts_mode"`
}

// defaultMagicPromptModes returns the default MagicPromptModes.
func defaultMagicPromptModes() MagicPromptModes {
	return MagicPromptModes{
		InvestigateIssueMode:         "plan",
		InvestigatePRMode:            "plan",
		InvestigateWorkflowRunMode:   "yolo",
		InvestigateSecurityAlertMode: "plan",
		InvestigateAdvisoryMode:      "plan",
		InvestigateLinearIssueMode:   "plan",
		InvestigateSentryIssueMode:   "plan",
		InvestigateOrbitTaskMode:     "plan",
		CodeReviewFixMode:            "plan",
		ReviewCommentsMode:           "plan",
		FinalReviewMode:              "yolo",
		ResolveConflictsMode:         "yolo",
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *MagicPromptModes) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPromptModes")
	if err != nil {
		return err
	}
	*x = MagicPromptModes{
		InvestigateIssueMode:         "plan",
		InvestigatePRMode:            "plan",
		InvestigateWorkflowRunMode:   "yolo",
		InvestigateSecurityAlertMode: "plan",
		InvestigateAdvisoryMode:      "plan",
		InvestigateLinearIssueMode:   "plan",
		InvestigateSentryIssueMode:   "plan",
		InvestigateOrbitTaskMode:     "plan",
		CodeReviewFixMode:            "plan",
		ReviewCommentsMode:           "plan",
		FinalReviewMode:              "yolo",
		ResolveConflictsMode:         "yolo",
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue_mode", alias: "", required: false, nullable: false}, &x.InvestigateIssueMode),
		decodeField(obj, fieldSpec{key: "investigate_pr_mode", alias: "", required: false, nullable: false}, &x.InvestigatePRMode),
		decodeField(obj, fieldSpec{key: "investigate_workflow_run_mode", alias: "", required: false, nullable: false}, &x.InvestigateWorkflowRunMode),
		decodeField(obj, fieldSpec{key: "investigate_security_alert_mode", alias: "", required: false, nullable: false}, &x.InvestigateSecurityAlertMode),
		decodeField(obj, fieldSpec{key: "investigate_advisory_mode", alias: "", required: false, nullable: false}, &x.InvestigateAdvisoryMode),
		decodeField(obj, fieldSpec{key: "investigate_linear_issue_mode", alias: "", required: false, nullable: false}, &x.InvestigateLinearIssueMode),
		decodeField(obj, fieldSpec{key: "investigate_sentry_issue_mode", alias: "", required: false, nullable: false}, &x.InvestigateSentryIssueMode),
		decodeField(obj, fieldSpec{key: "investigate_orbit_task_mode", alias: "", required: false, nullable: false}, &x.InvestigateOrbitTaskMode),
		decodeField(obj, fieldSpec{key: "code_review_fix_mode", alias: "", required: false, nullable: false}, &x.CodeReviewFixMode),
		decodeField(obj, fieldSpec{key: "review_comments_mode", alias: "", required: false, nullable: false}, &x.ReviewCommentsMode),
		decodeField(obj, fieldSpec{key: "final_review_mode", alias: "", required: false, nullable: false}, &x.FinalReviewMode),
		decodeField(obj, fieldSpec{key: "resolve_conflicts_mode", alias: "", required: false, nullable: false}, &x.ResolveConflictsMode),
	)
}

// MagicPromptOptions turns on optional steps that Jean appends to a magic
// prompt. Values are "on" or "off": project overrides store strings.
type MagicPromptOptions struct {
	InvestigateIssueOpenPR string `json:"investigate_issue_open_pr"`
	// Needs InvestigateIssueOpenPR.
	InvestigateIssueCoderabbitReview string `json:"investigate_issue_coderabbit_review"`
}

// defaultMagicPromptOptions returns the default MagicPromptOptions.
func defaultMagicPromptOptions() MagicPromptOptions {
	return MagicPromptOptions{InvestigateIssueOpenPR: "off", InvestigateIssueCoderabbitReview: "off"}
}

// UnmarshalJSON fills missing keys with the field default, rejects null, and
// drops unknown keys.
func (x *MagicPromptOptions) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "MagicPromptOptions")
	if err != nil {
		return err
	}
	*x = defaultMagicPromptOptions()
	return firstError(
		decodeField(obj, fieldSpec{key: "investigate_issue_open_pr", alias: "", required: false, nullable: false}, &x.InvestigateIssueOpenPR),
		decodeField(obj, fieldSpec{key: "investigate_issue_coderabbit_review", alias: "", required: false, nullable: false}, &x.InvestigateIssueCoderabbitReview),
	)
}

type UIState struct {
	ActiveWorktreeID                   *string                                `json:"active_worktree_id"`
	ActiveWorktreePath                 *string                                `json:"active_worktree_path"`
	LastActiveWorktreeID               *string                                `json:"last_active_worktree_id"`
	ActiveProjectID                    *string                                `json:"active_project_id"`
	ExpandedProjectIDs                 []string                               `json:"expanded_project_ids"`
	ExpandedFolderIDs                  []string                               `json:"expanded_folder_ids"`
	LeftSidebarSize                    *float64                               `json:"left_sidebar_size"`
	LeftSidebarVisible                 *bool                                  `json:"left_sidebar_visible"`
	FileBrowserSize                    *float64                               `json:"file_browser_size"`
	FileBrowserVisible                 *bool                                  `json:"file_browser_visible"`
	ZenMode                            *bool                                  `json:"zen_mode"`
	ActiveSessionIDs                   map[string]string                      `json:"active_session_ids"`
	InputDrafts                        map[string]string                      `json:"input_drafts"`
	PendingImages                      map[string][]PendingImageDraft         `json:"pending_images"`
	PendingTextFiles                   map[string][]PendingTextFileDraft      `json:"pending_text_files"`
	PendingFiles                       map[string][]PendingFileDraft          `json:"pending_files"`
	PendingSkills                      map[string][]PendingSkillDraft         `json:"pending_skills"`
	DismissedSetupScripts              []string                               `json:"dismissed_setup_scripts"`
	ExpandedQueuedPromptsSessions      []string                               `json:"expanded_queued_prompts_sessions"`
	ReviewSidebarVisible               *bool                                  `json:"review_sidebar_visible"`
	ModalTerminalOpen                  map[string]bool                        `json:"modal_terminal_open"`
	TerminalInstances                  map[string][]TerminalInstancePersisted `json:"terminal_instances"`
	TerminalActiveIDs                  map[string]string                      `json:"terminal_active_ids"`
	TerminalPanelOpen                  map[string]bool                        `json:"terminal_panel_open"`
	TerminalVisible                    *bool                                  `json:"terminal_visible"`
	TerminalHeight                     *float64                               `json:"terminal_height"`
	SessionTerminalIDs                 map[string]string                      `json:"session_terminal_ids"`
	SessionPrimarySurface              map[string]string                      `json:"session_primary_surface"`
	BrowserTabs                        map[string][]BrowserTabPersisted       `json:"browser_tabs"`
	BrowserActiveTabIDs                map[string]string                      `json:"browser_active_tab_ids"`
	BrowserModalOpen                   map[string]bool                        `json:"browser_modal_open"`
	ProjectAccessTimestamps            map[string]float64                     `json:"project_access_timestamps"`
	DashboardWorktreeCollapseOverrides map[string]bool                        `json:"dashboard_worktree_collapse_overrides"`
	ProjectCanvasSettings              map[string]ProjectCanvasSettings       `json:"project_canvas_settings"`
	PinnedRecentSessionIDs             []string                               `json:"pinned_recent_session_ids"`
	LastOpenedPerProject               map[string]LastOpenedEntry             `json:"last_opened_per_project"`
	SeenFailedWorkflowRunIDs           []uint64                               `json:"seen_failed_workflow_run_ids"`
	AutoResume                         []AutoResumeEntry                      `json:"auto_resume"`
	GitDiffViewMode                    *string                                `json:"git_diff_view_mode"`
	Version                            uint32                                 `json:"version"`
}

// defaultUIState returns the default UIState.
func defaultUIState() UIState {
	return UIState{
		ActiveWorktreeID:                   nil,
		ActiveWorktreePath:                 nil,
		LastActiveWorktreeID:               nil,
		ActiveProjectID:                    nil,
		ExpandedProjectIDs:                 []string{},
		ExpandedFolderIDs:                  []string{},
		LeftSidebarSize:                    nil,
		LeftSidebarVisible:                 nil,
		FileBrowserSize:                    nil,
		FileBrowserVisible:                 nil,
		ZenMode:                            nil,
		ActiveSessionIDs:                   map[string]string{},
		InputDrafts:                        map[string]string{},
		PendingImages:                      map[string][]PendingImageDraft{},
		PendingTextFiles:                   map[string][]PendingTextFileDraft{},
		PendingFiles:                       map[string][]PendingFileDraft{},
		PendingSkills:                      map[string][]PendingSkillDraft{},
		DismissedSetupScripts:              []string{},
		ExpandedQueuedPromptsSessions:      []string{},
		ReviewSidebarVisible:               nil,
		ModalTerminalOpen:                  map[string]bool{},
		TerminalInstances:                  map[string][]TerminalInstancePersisted{},
		TerminalActiveIDs:                  map[string]string{},
		TerminalPanelOpen:                  map[string]bool{},
		TerminalVisible:                    nil,
		TerminalHeight:                     nil,
		SessionTerminalIDs:                 map[string]string{},
		SessionPrimarySurface:              map[string]string{},
		BrowserTabs:                        map[string][]BrowserTabPersisted{},
		BrowserActiveTabIDs:                map[string]string{},
		BrowserModalOpen:                   map[string]bool{},
		ProjectAccessTimestamps:            map[string]float64{},
		DashboardWorktreeCollapseOverrides: map[string]bool{},
		ProjectCanvasSettings:              map[string]ProjectCanvasSettings{},
		PinnedRecentSessionIDs:             []string{},
		LastOpenedPerProject:               map[string]LastOpenedEntry{},
		SeenFailedWorkflowRunIDs:           []uint64{},
		AutoResume:                         []AutoResumeEntry{},
		GitDiffViewMode:                    nil,
		Version:                            1,
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *UIState) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "UIState")
	if err != nil {
		return err
	}
	*x = UIState{
		ActiveWorktreeID:                   nil,
		ActiveWorktreePath:                 nil,
		LastActiveWorktreeID:               nil,
		ActiveProjectID:                    nil,
		ExpandedProjectIDs:                 []string{},
		ExpandedFolderIDs:                  []string{},
		LeftSidebarSize:                    nil,
		LeftSidebarVisible:                 nil,
		FileBrowserSize:                    nil,
		FileBrowserVisible:                 nil,
		ZenMode:                            nil,
		ActiveSessionIDs:                   map[string]string{},
		InputDrafts:                        map[string]string{},
		PendingImages:                      map[string][]PendingImageDraft{},
		PendingTextFiles:                   map[string][]PendingTextFileDraft{},
		PendingFiles:                       map[string][]PendingFileDraft{},
		PendingSkills:                      map[string][]PendingSkillDraft{},
		DismissedSetupScripts:              []string{},
		ExpandedQueuedPromptsSessions:      []string{},
		ReviewSidebarVisible:               nil,
		ModalTerminalOpen:                  map[string]bool{},
		TerminalInstances:                  map[string][]TerminalInstancePersisted{},
		TerminalActiveIDs:                  map[string]string{},
		TerminalPanelOpen:                  map[string]bool{},
		TerminalVisible:                    nil,
		TerminalHeight:                     nil,
		SessionTerminalIDs:                 map[string]string{},
		SessionPrimarySurface:              map[string]string{},
		BrowserTabs:                        map[string][]BrowserTabPersisted{},
		BrowserActiveTabIDs:                map[string]string{},
		BrowserModalOpen:                   map[string]bool{},
		ProjectAccessTimestamps:            map[string]float64{},
		DashboardWorktreeCollapseOverrides: map[string]bool{},
		ProjectCanvasSettings:              map[string]ProjectCanvasSettings{},
		PinnedRecentSessionIDs:             []string{},
		LastOpenedPerProject:               map[string]LastOpenedEntry{},
		SeenFailedWorkflowRunIDs:           []uint64{},
		AutoResume:                         []AutoResumeEntry{},
		GitDiffViewMode:                    nil,
		Version:                            1,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "active_worktree_id", alias: "", required: false, nullable: true}, &x.ActiveWorktreeID),
		decodeField(obj, fieldSpec{key: "active_worktree_path", alias: "", required: false, nullable: true}, &x.ActiveWorktreePath),
		decodeField(obj, fieldSpec{key: "last_active_worktree_id", alias: "", required: false, nullable: true}, &x.LastActiveWorktreeID),
		decodeField(obj, fieldSpec{key: "active_project_id", alias: "", required: false, nullable: true}, &x.ActiveProjectID),
		decodeField(obj, fieldSpec{key: "expanded_project_ids", alias: "", required: false, nullable: false}, &x.ExpandedProjectIDs),
		decodeField(obj, fieldSpec{key: "expanded_folder_ids", alias: "", required: false, nullable: false}, &x.ExpandedFolderIDs),
		decodeField(obj, fieldSpec{key: "left_sidebar_size", alias: "", required: false, nullable: true}, &x.LeftSidebarSize),
		decodeField(obj, fieldSpec{key: "left_sidebar_visible", alias: "", required: false, nullable: true}, &x.LeftSidebarVisible),
		decodeField(obj, fieldSpec{key: "file_browser_size", alias: "", required: false, nullable: true}, &x.FileBrowserSize),
		decodeField(obj, fieldSpec{key: "file_browser_visible", alias: "", required: false, nullable: true}, &x.FileBrowserVisible),
		decodeField(obj, fieldSpec{key: "zen_mode", alias: "", required: false, nullable: true}, &x.ZenMode),
		decodeField(obj, fieldSpec{key: "active_session_ids", alias: "", required: false, nullable: false}, &x.ActiveSessionIDs),
		decodeField(obj, fieldSpec{key: "input_drafts", alias: "", required: false, nullable: false}, &x.InputDrafts),
		decodeField(obj, fieldSpec{key: "pending_images", alias: "", required: false, nullable: false}, &x.PendingImages),
		decodeField(obj, fieldSpec{key: "pending_text_files", alias: "", required: false, nullable: false}, &x.PendingTextFiles),
		decodeField(obj, fieldSpec{key: "pending_files", alias: "", required: false, nullable: false}, &x.PendingFiles),
		decodeField(obj, fieldSpec{key: "pending_skills", alias: "", required: false, nullable: false}, &x.PendingSkills),
		decodeField(obj, fieldSpec{key: "dismissed_setup_scripts", alias: "", required: false, nullable: false}, &x.DismissedSetupScripts),
		decodeField(obj, fieldSpec{key: "expanded_queued_prompts_sessions", alias: "", required: false, nullable: false}, &x.ExpandedQueuedPromptsSessions),
		decodeField(obj, fieldSpec{key: "review_sidebar_visible", alias: "", required: false, nullable: true}, &x.ReviewSidebarVisible),
		decodeField(obj, fieldSpec{key: "modal_terminal_open", alias: "", required: false, nullable: false}, &x.ModalTerminalOpen),
		decodeField(obj, fieldSpec{key: "terminal_instances", alias: "", required: false, nullable: false}, &x.TerminalInstances),
		decodeField(obj, fieldSpec{key: "terminal_active_ids", alias: "", required: false, nullable: false}, &x.TerminalActiveIDs),
		decodeField(obj, fieldSpec{key: "terminal_panel_open", alias: "", required: false, nullable: false}, &x.TerminalPanelOpen),
		decodeField(obj, fieldSpec{key: "terminal_visible", alias: "", required: false, nullable: true}, &x.TerminalVisible),
		decodeField(obj, fieldSpec{key: "terminal_height", alias: "", required: false, nullable: true}, &x.TerminalHeight),
		decodeField(obj, fieldSpec{key: "session_terminal_ids", alias: "", required: false, nullable: false}, &x.SessionTerminalIDs),
		decodeField(obj, fieldSpec{key: "session_primary_surface", alias: "", required: false, nullable: false}, &x.SessionPrimarySurface),
		decodeField(obj, fieldSpec{key: "browser_tabs", alias: "", required: false, nullable: false}, &x.BrowserTabs),
		decodeField(obj, fieldSpec{key: "browser_active_tab_ids", alias: "", required: false, nullable: false}, &x.BrowserActiveTabIDs),
		decodeField(obj, fieldSpec{key: "browser_modal_open", alias: "", required: false, nullable: false}, &x.BrowserModalOpen),
		decodeField(obj, fieldSpec{key: "project_access_timestamps", alias: "", required: false, nullable: false}, &x.ProjectAccessTimestamps),
		decodeField(obj, fieldSpec{key: "dashboard_worktree_collapse_overrides", alias: "", required: false, nullable: false}, &x.DashboardWorktreeCollapseOverrides),
		decodeField(obj, fieldSpec{key: "project_canvas_settings", alias: "", required: false, nullable: false}, &x.ProjectCanvasSettings),
		decodeField(obj, fieldSpec{key: "pinned_recent_session_ids", alias: "", required: false, nullable: false}, &x.PinnedRecentSessionIDs),
		decodeField(obj, fieldSpec{key: "last_opened_per_project", alias: "", required: false, nullable: false}, &x.LastOpenedPerProject),
		decodeField(obj, fieldSpec{key: "seen_failed_workflow_run_ids", alias: "", required: false, nullable: false}, &x.SeenFailedWorkflowRunIDs),
		decodeField(obj, fieldSpec{key: "auto_resume", alias: "", required: false, nullable: false}, &x.AutoResume),
		decodeField(obj, fieldSpec{key: "git_diff_view_mode", alias: "", required: false, nullable: true}, &x.GitDiffViewMode),
		decodeField(obj, fieldSpec{key: "version", alias: "", required: false, nullable: false}, &x.Version),
	)
}

type AutoResumeEntry struct {
	SessionID  string          `json:"session_id"`
	ResumeAtMs *float64        `json:"resume_at_ms"`
	SendArgs   json.RawMessage `json:"send_args"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *AutoResumeEntry) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "AutoResumeEntry")
	if err != nil {
		return err
	}
	*x = AutoResumeEntry{
		ResumeAtMs: nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "session_id", alias: "", required: true, nullable: false}, &x.SessionID),
		decodeField(obj, fieldSpec{key: "resume_at_ms", alias: "", required: false, nullable: true}, &x.ResumeAtMs),
		decodeField(obj, fieldSpec{key: "send_args", alias: "", required: true, nullable: true}, &x.SendArgs),
	)
}

type LastOpenedEntry struct {
	WorktreeID string `json:"worktree_id"`
	SessionID  string `json:"session_id"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *LastOpenedEntry) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "LastOpenedEntry")
	if err != nil {
		return err
	}
	*x = LastOpenedEntry{}
	return firstError(
		decodeField(obj, fieldSpec{key: "worktree_id", alias: "", required: true, nullable: false}, &x.WorktreeID),
		decodeField(obj, fieldSpec{key: "session_id", alias: "", required: true, nullable: false}, &x.SessionID),
	)
}

type TerminalInstancePersisted struct {
	ID          string    `json:"id"`
	Command     *string   `json:"command"`
	CommandArgs *[]string `json:"command_args"`
	Label       string    `json:"label"`
	Kind        *string   `json:"kind"`
	SessionID   *string   `json:"session_id"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *TerminalInstancePersisted) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "TerminalInstancePersisted")
	if err != nil {
		return err
	}
	*x = TerminalInstancePersisted{
		Command:     nil,
		CommandArgs: nil,
		Kind:        nil,
		SessionID:   nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "command", alias: "", required: false, nullable: true}, &x.Command),
		decodeField(obj, fieldSpec{key: "command_args", alias: "", required: false, nullable: true}, &x.CommandArgs),
		decodeField(obj, fieldSpec{key: "label", alias: "", required: true, nullable: false}, &x.Label),
		decodeField(obj, fieldSpec{key: "kind", alias: "", required: false, nullable: true}, &x.Kind),
		decodeField(obj, fieldSpec{key: "session_id", alias: "", required: false, nullable: true}, &x.SessionID),
	)
}

type BrowserTabPersisted struct {
	ID    string  `json:"id"`
	URL   string  `json:"url"`
	Title *string `json:"title"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *BrowserTabPersisted) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "BrowserTabPersisted")
	if err != nil {
		return err
	}
	*x = BrowserTabPersisted{
		Title: nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "url", alias: "", required: true, nullable: false}, &x.URL),
		decodeField(obj, fieldSpec{key: "title", alias: "", required: false, nullable: true}, &x.Title),
	)
}

type PendingImageDraft struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Filename string `json:"filename"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PendingImageDraft) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PendingImageDraft")
	if err != nil {
		return err
	}
	*x = PendingImageDraft{}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "path", alias: "", required: true, nullable: false}, &x.Path),
		decodeField(obj, fieldSpec{key: "filename", alias: "", required: true, nullable: false}, &x.Filename),
	)
}

type PendingTextFileDraft struct {
	ID        string                 `json:"id"`
	Path      string                 `json:"path"`
	Filename  string                 `json:"filename"`
	Size      uint64                 `json:"size"`
	Content   *string                `json:"content,omitempty"`
	TableRows *PendingTableRowsDraft `json:"table_rows,omitempty"`
	ImageNote *PendingImageNoteDraft `json:"image_note,omitempty"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PendingTextFileDraft) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PendingTextFileDraft")
	if err != nil {
		return err
	}
	*x = PendingTextFileDraft{
		Content:   nil,
		TableRows: nil,
		ImageNote: nil,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "path", alias: "", required: true, nullable: false}, &x.Path),
		decodeField(obj, fieldSpec{key: "filename", alias: "", required: true, nullable: false}, &x.Filename),
		decodeField(obj, fieldSpec{key: "size", alias: "", required: true, nullable: false}, &x.Size),
		decodeField(obj, fieldSpec{key: "content", alias: "", required: false, nullable: true}, &x.Content),
		decodeField(obj, fieldSpec{key: "table_rows", alias: "", required: false, nullable: true}, &x.TableRows),
		decodeField(obj, fieldSpec{key: "image_note", alias: "", required: false, nullable: true}, &x.ImageNote),
	)
}

type PendingImageNoteDraft struct {
	ImagePath string `json:"image_path"`
	Label     string `json:"label"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PendingImageNoteDraft) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PendingImageNoteDraft")
	if err != nil {
		return err
	}
	*x = PendingImageNoteDraft{}
	return firstError(
		decodeField(obj, fieldSpec{key: "image_path", alias: "", required: true, nullable: false}, &x.ImagePath),
		decodeField(obj, fieldSpec{key: "label", alias: "", required: false, nullable: false}, &x.Label),
	)
}

type PendingTableRowsDraft struct {
	TableKey string            `json:"table_key"`
	Rows     []uint32          `json:"rows"`
	Notes    map[uint32]string `json:"notes,omitempty"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PendingTableRowsDraft) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PendingTableRowsDraft")
	if err != nil {
		return err
	}
	*x = PendingTableRowsDraft{
		Notes: map[uint32]string{},
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "table_key", alias: "", required: true, nullable: false}, &x.TableKey),
		decodeField(obj, fieldSpec{key: "rows", alias: "", required: true, nullable: false}, &x.Rows),
		decodeField(obj, fieldSpec{key: "notes", alias: "", required: false, nullable: false}, &x.Notes),
	)
}

type PendingFileDraft struct {
	ID                string  `json:"id"`
	RelativePath      string  `json:"relative_path"`
	SourceRootPath    *string `json:"source_root_path,omitempty"`
	SourceProjectID   *string `json:"source_project_id,omitempty"`
	SourceProjectName *string `json:"source_project_name,omitempty"`
	Extension         string  `json:"extension"`
	IsDirectory       bool    `json:"is_directory"`
	Attached          bool    `json:"attached,omitempty"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PendingFileDraft) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PendingFileDraft")
	if err != nil {
		return err
	}
	*x = PendingFileDraft{
		SourceRootPath:    nil,
		SourceProjectID:   nil,
		SourceProjectName: nil,
		Attached:          false,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "relative_path", alias: "", required: true, nullable: false}, &x.RelativePath),
		decodeField(obj, fieldSpec{key: "source_root_path", alias: "", required: false, nullable: true}, &x.SourceRootPath),
		decodeField(obj, fieldSpec{key: "source_project_id", alias: "", required: false, nullable: true}, &x.SourceProjectID),
		decodeField(obj, fieldSpec{key: "source_project_name", alias: "", required: false, nullable: true}, &x.SourceProjectName),
		decodeField(obj, fieldSpec{key: "extension", alias: "", required: true, nullable: false}, &x.Extension),
		decodeField(obj, fieldSpec{key: "is_directory", alias: "", required: true, nullable: false}, &x.IsDirectory),
		decodeField(obj, fieldSpec{key: "attached", alias: "", required: false, nullable: false}, &x.Attached),
	)
}

type PendingSkillDraft struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *PendingSkillDraft) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "PendingSkillDraft")
	if err != nil {
		return err
	}
	*x = PendingSkillDraft{}
	return firstError(
		decodeField(obj, fieldSpec{key: "id", alias: "", required: true, nullable: false}, &x.ID),
		decodeField(obj, fieldSpec{key: "name", alias: "", required: true, nullable: false}, &x.Name),
		decodeField(obj, fieldSpec{key: "path", alias: "", required: true, nullable: false}, &x.Path),
	)
}

type ProjectCanvasSettings struct {
	WorktreeSortMode *string     `json:"worktree_sort_mode"`
	PinnedLabels     []LabelData `json:"pinned_labels,omitempty"`
}

// defaultProjectCanvasSettings returns the default ProjectCanvasSettings.
func defaultProjectCanvasSettings() ProjectCanvasSettings {
	return ProjectCanvasSettings{
		WorktreeSortMode: nil,
		PinnedLabels:     []LabelData{},
	}
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *ProjectCanvasSettings) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "ProjectCanvasSettings")
	if err != nil {
		return err
	}
	*x = ProjectCanvasSettings{
		WorktreeSortMode: nil,
		PinnedLabels:     []LabelData{},
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "worktree_sort_mode", alias: "", required: false, nullable: true}, &x.WorktreeSortMode),
		decodeField(obj, fieldSpec{key: "pinned_labels", alias: "", required: false, nullable: false}, &x.PinnedLabels),
	)
}

type LabelData struct {
	Name   string `json:"name"`
	Color  string `json:"color"`
	Pinned bool   `json:"pinned,omitempty"`
}

// UnmarshalJSON fills missing keys with the field default, rejects missing
// required keys and null in non-nullable fields, and drops unknown keys.
func (x *LabelData) UnmarshalJSON(data []byte) error {
	obj, err := decodeObject(data, "LabelData")
	if err != nil {
		return err
	}
	*x = LabelData{
		Pinned: false,
	}
	return firstError(
		decodeField(obj, fieldSpec{key: "name", alias: "", required: true, nullable: false}, &x.Name),
		decodeField(obj, fieldSpec{key: "color", alias: "", required: true, nullable: false}, &x.Color),
		decodeField(obj, fieldSpec{key: "pinned", alias: "", required: false, nullable: false}, &x.Pinned),
	)
}
