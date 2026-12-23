package preferences

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

const serverPreferencesSchemaVersion = 1

// clientOnlyPreferenceKeys stay per client: server preferences omit them and
// update_server_preferences rejects them.
var clientOnlyPreferenceKeys = map[string]bool{
	"theme": true, "terminal": true, "terminal_renderer": true, "terminal_font": true,
	"terminal_font_size": true, "terminal_font_custom": true, "editor": true, "open_in": true,
	"ui_font_size": true, "chat_font_size": true, "ui_font": true, "chat_font": true,
	"font_weight": true, "keybindings": true, "applied_keybinding_migrations": true,
	"syntax_theme_dark": true, "syntax_theme_light": true, "file_edit_mode": true,
	"waiting_sound": true, "review_sound": true, "web_access_sounds_enabled": true,
	"desktop_notifications_enabled": true, "push_hide_session_names": true, "push_muted_kinds": true, "push_away_minutes": true, "debug_mode_enabled": true,
	"has_seen_feature_tour": true, "has_seen_external_display_zoom_tip": true,
	"zoom_level": true, "mobile_zoom_level": true, "sync_zoom_levels": true,
	"window_vibrancy": true, "finished_session_animation_enabled": true,
	"terminal_background": true, "terminal_background_custom": true,
}

// secretPreferenceKeys are replaced by "<key>_configured" booleans.
var secretPreferenceKeys = []string{"linear_api_key", "plane_api_key", "orbit_api_token", "sentry_auth_token", "http_server_token"}

// ServerPreferencesEnvelope is the get/update_server_preferences result.
type ServerPreferencesEnvelope struct {
	SchemaVersion uint32         `json:"schemaVersion"`
	Revision      string         `json:"revision"`
	Preferences   map[string]any `json:"preferences"`
}

// serverPreferencesValue is the preferences as a JSON value without
// client-only keys and secrets. Numbers stay json.Number so u64 values keep
// their digits, and maps sort keys at every depth.
func serverPreferencesValue(p AppPreferences) (map[string]any, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("Serialize error: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value map[string]any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("Serialize error: %v", err)
	}
	for key := range clientOnlyPreferenceKeys {
		delete(value, key)
	}
	for _, key := range secretPreferenceKeys {
		secret, _ := value[key].(string)
		delete(value, key)
		value[key+"_configured"] = secret != ""
	}
	return value, nil
}

// preferencesRevision hashes the compact JSON with SipHash-1-3 and zero keys.
// Earlier Jean versions computed revisions the same way.
func preferencesRevision(value map[string]any) (string, error) {
	data, err := marshalCompact(value)
	if err != nil {
		return "", fmt.Errorf("Serialize error: %v", err)
	}
	return strconv.FormatUint(hashStr(data), 10), nil
}

// GetServerPreferences backs the get_server_preferences command.
func GetServerPreferences(rt *core.Runtime) (ServerPreferencesEnvelope, error) {
	p, err := Load(rt)
	if err != nil {
		return ServerPreferencesEnvelope{}, err
	}
	value, err := serverPreferencesValue(p)
	if err != nil {
		return ServerPreferencesEnvelope{}, err
	}
	revision, err := preferencesRevision(value)
	if err != nil {
		return ServerPreferencesEnvelope{}, err
	}
	return ServerPreferencesEnvelope{SchemaVersion: serverPreferencesSchemaVersion, Revision: revision, Preferences: value}, nil
}

// UpdateServerPreferences backs the update_server_preferences command: optimistic
// concurrency on the revision, then a patch of server-wide keys only.
func UpdateServerPreferences(ctx context.Context, rt *core.Runtime, patch json.RawMessage, expectedRevision string) (ServerPreferencesEnvelope, error) {
	current, err := GetServerPreferences(rt)
	if err != nil {
		return ServerPreferencesEnvelope{}, err
	}
	if current.Revision != expectedRevision {
		return ServerPreferencesEnvelope{}, errors.New("Server preferences changed; reload settings and try again")
	}
	patchObj, ok := asObject(patch)
	if !ok {
		return ServerPreferencesEnvelope{}, errors.New("Preference patch must be an object")
	}
	keys := make([]string, 0, len(patchObj))
	for k := range patchObj {
		keys = append(keys, k)
	}
	sort.Strings(keys) // the first client-only key in key order is reported
	for _, k := range keys {
		if clientOnlyPreferenceKeys[k] {
			return ServerPreferencesEnvelope{}, fmt.Errorf("'%s' is a client-only preference", k)
		}
	}
	if err := Patch(ctx, rt, patch); err != nil {
		return ServerPreferencesEnvelope{}, err
	}
	return GetServerPreferences(rt)
}

// --- Capabilities ---

// MagicPromptCapability is one default magic prompt the server publishes.
type MagicPromptCapability struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	DefaultPrompt string `json:"defaultPrompt"`
}

// ServerCapabilitiesEnvelope is the get_server_capabilities result.
type ServerCapabilitiesEnvelope struct {
	SchemaVersion  uint32                  `json:"schemaVersion"`
	AppVersion     string                  `json:"appVersion"`
	APIProtocol    uint32                  `json:"apiProtocol"`
	APIProtocolMin uint32                  `json:"apiProtocolMin"`
	Capabilities   map[string]uint32       `json:"capabilities"`
	MagicPrompts   []MagicPromptCapability `json:"magicPrompts"`
	// MachineName names this server in clients that only know its address.
	MachineName string `json:"machineName,omitempty"`
}

// MachineName is JEAN_SERVER_NAME, else the OS hostname.
func MachineName() string {
	if name := strings.TrimSpace(os.Getenv("JEAN_SERVER_NAME")); name != "" {
		return name
	}
	host, _ := os.Hostname()
	return strings.TrimSpace(host)
}

// appVersion is the app version. The host sets it at startup with
// SetAppVersion; until then it is a fixed fallback.
var appVersion = "1.0.20"

// SetAppVersion records the running binary's product version.
func SetAppVersion(v string) { appVersion = v }

// GetServerCapabilities backs the get_server_capabilities command.
func GetServerCapabilities() ServerCapabilitiesEnvelope {
	prompts := []MagicPromptCapability{
		{"investigate_issue", "Investigate issue", DefaultInvestigateIssuePrompt},
		{"investigate_pr", "Investigate pull request", DefaultInvestigatePRPrompt},
		{"pr_content", "Pull request content", DefaultPRContentPrompt},
		{"commit_message", "Commit message", DefaultCommitMessagePrompt},
		{"code_review", "Code review", DefaultCodeReviewPrompt},
		{"final_review", "Final review", finalReviewCapabilityPrompt},
		{"context_summary", "Context summary", DefaultContextSummaryPrompt},
		{"resolve_conflicts", "Resolve conflicts", DefaultResolveConflictsPrompt},
		{"investigate_workflow_run", "Investigate workflow run", DefaultInvestigateWorkflowRunPrompt},
		{"release_notes", "Release notes", DefaultReleaseNotesPrompt},
		{"session_naming", "Session naming", DefaultSessionNamingPrompt},
		{"parallel_execution", "Parallel execution", DefaultParallelExecutionPrompt()},
		{"global_system_prompt", "Global system prompt", DefaultGlobalSystemPrompt},
		{"server_system_prompt", "Server system prompt", DefaultServerSystemPrompt},
		{"provider_switch_handoff", "Provider switch handoff", DefaultProviderSwitchHandoffPrompt},
		{"investigate_security_alert", "Investigate security alert", DefaultInvestigateSecurityAlertPrompt},
		{"investigate_advisory", "Investigate advisory", DefaultInvestigateAdvisoryPrompt},
		{"investigate_linear_issue", "Investigate Linear issue", DefaultInvestigateLinearIssuePrompt},
		{"investigate_sentry_issue", "Investigate Sentry issue", DefaultInvestigateSentryIssuePrompt},
		{"investigate_orbit_task", "Investigate Orbit task", DefaultInvestigateOrbitTaskPrompt},
		{"review_comments", "Review comments", DefaultReviewCommentsPrompt},
	}
	return ServerCapabilitiesEnvelope{
		SchemaVersion:  1,
		AppVersion:     appVersion,
		APIProtocol:    1,
		APIProtocolMin: 1,
		Capabilities:   map[string]uint32{"multiServerTransport": 1, "cross_server_worktrees": 1, "project_env_files": 1},
		MagicPrompts:   prompts,
		MachineName:    MachineName(),
	}
}

// --- SipHash-1-3 ---

// hashStr hashes the bytes plus a 0xff terminator with SipHash-1-3 and zero
// keys.
func hashStr(s []byte) uint64 {
	data := append(append([]byte{}, s...), 0xff)
	v0, v1, v2, v3 := uint64(0x736f6d6570736575), uint64(0x646f72616e646f6d), uint64(0x6c7967656e657261), uint64(0x7465646279746573)
	round := func() {
		v0 += v1
		v1 = bits.RotateLeft64(v1, 13) ^ v0
		v0 = bits.RotateLeft64(v0, 32)
		v2 += v3
		v3 = bits.RotateLeft64(v3, 16) ^ v2
		v0 += v3
		v3 = bits.RotateLeft64(v3, 21) ^ v0
		v2 += v1
		v1 = bits.RotateLeft64(v1, 17) ^ v2
		v2 = bits.RotateLeft64(v2, 32)
	}
	last := uint64(len(data)) << 56
	for ; len(data) >= 8; data = data[8:] {
		m := binary.LittleEndian.Uint64(data)
		v3 ^= m
		round()
		v0 ^= m
	}
	for i, c := range data {
		last |= uint64(c) << (8 * i)
	}
	v3 ^= last
	round()
	v0 ^= last
	v2 ^= 0xff
	round()
	round()
	round()
	return v0 ^ v1 ^ v2 ^ v3
}
