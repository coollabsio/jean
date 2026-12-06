package preferences

import "runtime"

// defaultTerminal returns the default terminal app for this OS.
func defaultTerminal() string {
	if runtime.GOOS == "windows" {
		return "powershell"
	}
	return "terminal"
}

// defaultKeybindings returns the default keyboard shortcuts.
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

// Default returns the default AppPreferences: what load_preferences returns
// when preferences.json does not exist.
func Default() AppPreferences { return defaultAppPreferences() }

// DefaultUIState returns the default UIState.
func DefaultUIState() UIState { return defaultUIState() }
