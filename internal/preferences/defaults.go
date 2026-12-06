package preferences

import "runtime"

// defaultTerminal mirrors Rust's cfg-dependent default_terminal().
func defaultTerminal() string {
	if runtime.GOOS == "windows" {
		return "powershell"
	}
	return "terminal"
}

// defaultKeybindings mirrors Rust's default_keybindings().
func defaultKeybindings() map[string]string {
	return map[string]string{
		"focus_chat_input":    "mod+l",
		"toggle_left_sidebar": "mod+1",
		"open_preferences":    "mod+comma",
		"open_commit_modal":   "mod+shift+c",
		"open_pull_request":   "mod+shift+p",
		"open_git_diff":       "mod+g",
		"execute_run":         "mod+r",
	}
}

// Default returns Rust's AppPreferences::default(): what load_preferences
// returns when preferences.json does not exist.
func Default() AppPreferences { return defaultAppPreferences() }

// DefaultUIState returns Rust's UIState::default().
func DefaultUIState() UIState { return defaultUIState() }
