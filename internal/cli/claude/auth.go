package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// AuthStatus mirrors ClaudeAuthStatus.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
	Email         *string `json:"email"`
}

func authFailure(msg string) AuthStatus { return AuthStatus{Error: &msg} }

// nonOAuthAuthEnvKeys let Claude run without an Anthropic OAuth login: an
// API key or bearer token, or a third-party provider.
var nonOAuthAuthEnvKeys = []string{
	"ANTHROPIC_API_KEY",
	"ANTHROPIC_AUTH_TOKEN",
	"CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY",
}

func authEnvValueEnabled(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

func processEnvProvidesAuth() bool {
	for _, key := range nonOAuthAuthEnvKeys {
		if authEnvValueEnabled(os.Getenv(key)) {
			return true
		}
	}
	return false
}

// settingsProvideAuth reports whether Claude settings.json content sets
// apiKeyHelper or a provider/API-key entry in its env block.
func settingsProvideAuth(raw []byte) bool {
	var settings map[string]json.RawMessage
	if json.Unmarshal(raw, &settings) != nil {
		return false
	}
	var helper string
	if json.Unmarshal(settings["apiKeyHelper"], &helper) == nil && strings.TrimSpace(helper) != "" {
		return true
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(settings["env"], &env) != nil {
		return false
	}
	for _, key := range nonOAuthAuthEnvKeys {
		var value string
		if json.Unmarshal(env[key], &value) == nil && authEnvValueEnabled(value) {
			return true
		}
	}
	return false
}

// readUserSettings reads ~/.claude/settings.json, inside the distro in WSL
// mode.
func readUserSettings() ([]byte, bool) {
	if wsl := platform.GetWSLConfig(); wsl.Enabled {
		home, err := platform.GetWSLHomeDir(wsl.Distro)
		if err != nil {
			return nil, false
		}
		out, err := platform.WSLAwareCommand("cat", "", strings.TrimRight(home, "/")+"/.claude/settings.json").Output()
		return out, err == nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, false
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	return data, err == nil
}

// credentialsOrEnvAuthenticated is the fallback when `claude auth status`
// says logged out or fails: OAuth tokens, API keys, providers, or
// apiKeyHelper from the process env or settings.json.
func credentialsOrEnvAuthenticated() bool {
	if processEnvProvidesAuth() {
		return true
	}
	if raw, ok := readUserSettings(); ok && settingsProvideAuth(raw) {
		return true
	}
	_, creds, err := loadCredentials()
	return err == nil && creds.hasAccessToken()
}

// CheckAuth mirrors check_claude_cli_auth: `claude auth status`, with the
// credentials/env fallback for its false negatives.
func CheckAuth(_ context.Context, rt *core.Runtime) (AuthStatus, error) {
	wsl := platform.GetWSLConfig()
	binary := ResolveBinary(rt)

	if !wsl.Enabled && !platform.Exists(binary) {
		return authFailure("Claude CLI not installed"), nil
	}
	if wsl.Enabled && !resolvedBinaryInstalledInWSL(wsl.Distro, binary) {
		return authFailure("Claude CLI not installed inside WSL"), nil
	}

	cmd := platform.WSLAwareCommand(binary, "", "auth", "status")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && !isExitError(err) {
		return AuthStatus{}, fmt.Errorf("Failed to execute Claude CLI: %v", err)
	}

	if err == nil {
		out := strings.TrimSpace(stdout.String())
		var status struct {
			LoggedIn any `json:"loggedIn"`
			Email    any `json:"email"`
		}
		if json.Unmarshal([]byte(out), &status) == nil && status.LoggedIn == true {
			result := AuthStatus{Authenticated: true}
			if email, ok := status.Email.(string); ok {
				result.Email = &email
			}
			return result, nil
		}
		if credentialsOrEnvAuthenticated() {
			return AuthStatus{Authenticated: true}, nil
		}
		if out == "" {
			out = "Not authenticated"
		}
		return authFailure(out), nil
	}

	msg := strings.TrimSpace(stderr.String())
	log.Printf("Claude CLI auth check failed: %s", msg)
	if credentialsOrEnvAuthenticated() {
		return AuthStatus{Authenticated: true}, nil
	}
	if msg == "" {
		msg = "Not authenticated"
	}
	return authFailure(msg), nil
}
