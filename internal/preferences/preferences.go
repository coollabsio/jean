package preferences

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const preferencesFileName = "preferences.json"

// appDataDir returns the data directory, created on demand.
func appDataDir(rt *core.Runtime) (string, error) {
	if err := os.MkdirAll(rt.DataDir, 0o755); err != nil {
		return "", fmt.Errorf("Failed to create app data directory: %v", err)
	}
	return rt.DataDir, nil
}

func preferencesPath(rt *core.Runtime) (string, error) {
	dir, err := appDataDir(rt)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, preferencesFileName), nil
}

// --- Hooks for behavior owned by other modules ---

// CLISourceDetector reports that a backend's Jean-managed CLI is missing and
// a system PATH install exists.
type CLISourceDetector func(rt *core.Runtime) bool

// BeforeSaveHook runs in save_preferences before the file is written. old is
// the stored preferences, or nil when they cannot be loaded. An error aborts
// the save. The Sentry integration uses it to clear region caches on projects.
type BeforeSaveHook func(ctx context.Context, rt *core.Runtime, old *AppPreferences, next *AppPreferences) error

// AfterSaveHook runs after save_preferences wrote the file. The Jean MCP
// server uses it to resync its socket.
type AfterSaveHook func(ctx context.Context, rt *core.Runtime, saved AppPreferences)

// cliSourceFields are the CLI sources that load_preferences switches to
// "path" when the user never chose one (issue #387).
var cliSourceFields = map[string]func(*AppPreferences) *string{
	"coderabbit_cli_source": func(p *AppPreferences) *string { return &p.CoderabbitCLISource },
	"claude_cli_source":     func(p *AppPreferences) *string { return &p.ClaudeCLISource },
	"codex_cli_source":      func(p *AppPreferences) *string { return &p.CodexCLISource },
	"opencode_cli_source":   func(p *AppPreferences) *string { return &p.OpencodeCLISource },
}

var (
	hooksMu        sync.RWMutex
	cliDetectors   = map[string]CLISourceDetector{}
	editorDetector func() string
	beforeSave     []BeforeSaveHook
	afterSave      []AfterSaveHook
)

// RegisterEditorDetector lets the desktop select a local editor on first launch.
func RegisterEditorDetector(detect func() string) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	editorDetector = detect
}

// RegisterCLISourceDetector sets the detector for one of the keys in
// cliSourceFields. Without a detector, the source is never auto-selected.
func RegisterCLISourceDetector(sourceKey string, detect CLISourceDetector) {
	if _, ok := cliSourceFields[sourceKey]; !ok {
		panic("preferences: no auto-selected CLI source " + sourceKey)
	}
	hooksMu.Lock()
	defer hooksMu.Unlock()
	cliDetectors[sourceKey] = detect
}

// OnBeforeSave adds a hook that runs before every save_preferences write.
func OnBeforeSave(h BeforeSaveHook) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	beforeSave = append(beforeSave, h)
}

// OnAfterSave adds a hook that runs after every save_preferences write.
func OnAfterSave(h AfterSaveHook) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	afterSave = append(afterSave, h)
}

// autoSelectLocalTools fills missing tool preferences from local installs.
// A saved editor or CLI source always wins.
func autoSelectLocalTools(rt *core.Runtime, p *AppPreferences, raw map[string]json.RawMessage) bool {
	hooksMu.RLock()
	defer hooksMu.RUnlock()
	keys := make([]string, 0, len(cliDetectors))
	for k := range cliDetectors {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	changed := false
	if _, saved := raw["editor"]; !saved && editorDetector != nil {
		if editor := editorDetector(); editor != "" {
			p.Editor = editor
			changed = true
		}
	}
	for _, key := range keys {
		if _, saved := raw[key]; saved {
			continue
		}
		field := cliSourceFields[key](p)
		if *field == "jean" && cliDetectors[key](rt) {
			*field = "path"
			changed = true
		}
	}
	return changed
}

// --- Load ---

// Load backs the load_preferences command: it applies every migration and
// rewrites preferences.json when one changed something.
func Load(rt *core.Runtime) (AppPreferences, error) {
	path, err := preferencesPath(rt)
	if err != nil {
		return AppPreferences{}, err
	}
	p, raw, found, err := readPreferencesFile(path)
	if err != nil {
		return AppPreferences{}, err
	}
	if !found {
		p = Default()
		if autoSelectLocalTools(rt, &p, nil) {
			_ = writePreferencesFile(path, p)
		}
		return p, nil
	}

	needsResave := p.MagicPrompts.migrateDefaults()
	needsResave = migrateFinalReviewPreferences(&p, raw) || needsResave
	if !p.JeanMCPEnabled {
		p.JeanMCPEnabled = true
		needsResave = true
	}
	if host, err := normalizeBrowserDefaultHost(p.BrowserDefaultHost); err != nil {
		p.BrowserDefaultHost = nil
		needsResave = true
	} else if !equalStringPtr(host, p.BrowserDefaultHost) {
		p.BrowserDefaultHost = host
		needsResave = true
	}
	needsResave = migratePlanDefaultExecutionMode(&p) || needsResave
	if model, ok := migrateDefaultClaudeModel(p.SelectedModel); ok {
		p.SelectedModel = model
		needsResave = true
	}
	needsResave = p.MagicPromptModels.migrateLegacyDefaults() || needsResave
	if p.BranchNamingModel == "haiku" {
		p.BranchNamingModel = "sonnet"
		needsResave = true
	}
	needsResave = autoSelectLocalTools(rt, &p, raw) || needsResave
	if p.SessionNamingModel == "haiku" {
		p.SessionNamingModel = "sonnet"
		needsResave = true
	}
	needsResave = loadCLIProfileSettings(&p) || needsResave

	if needsResave {
		_ = writePreferencesFile(path, p)
	}
	return p, nil
}

// Read loads preferences for other modules. It applies the in-memory
// migrations only and never writes the file.
func Read(rt *core.Runtime) (AppPreferences, error) {
	path, err := preferencesPath(rt)
	if err != nil {
		return AppPreferences{}, err
	}
	p, raw, found, err := readPreferencesFile(path)
	if err != nil {
		return AppPreferences{}, err
	}
	if !found {
		p = Default()
		autoSelectLocalTools(rt, &p, nil)
		return p, nil
	}
	p.JeanMCPEnabled = true
	p.MagicPrompts.migrateDefaults()
	migratePlanDefaultExecutionMode(&p)
	migrateFinalReviewPreferences(&p, raw)
	autoSelectLocalTools(rt, &p, raw)
	return p, nil
}

func readPreferencesFile(path string) (p AppPreferences, raw map[string]json.RawMessage, found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil, false, nil
	}
	if err != nil {
		return p, nil, false, fmt.Errorf("Failed to read preferences file: %v", err)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return p, nil, false, fmt.Errorf("Failed to parse preferences: %v", err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return p, nil, false, fmt.Errorf("Failed to parse preferences: %v", err)
	}
	p.CustomMagicCommands = validMagicCommands(p.CustomMagicCommands)
	return p, raw, true, nil
}

func equalStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// --- CLI profiles (settings live in ~/.claude/settings.jean.<slug>.json) ---

func slugifyProfileName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func cliProfilePath(name string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", errors.New("No home directory found")
	}
	slug := slugifyProfileName(name)
	if slug == "" {
		return "", errors.New("Profile name is empty")
	}
	return filepath.Join(home, ".claude", "settings.jean."+slug+".json"), nil
}

// loadCLIProfileSettings moves settings_json stored in preferences.json into
// the profile files, then loads each profile's settings from its file.
func loadCLIProfileSettings(p *AppPreferences) bool {
	moved := false
	for i := range p.CustomCLIProfiles {
		profile := &p.CustomCLIProfiles[i]
		path, err := cliProfilePath(profile.Name)
		if err != nil {
			log.Printf("Failed to get CLI profile path for '%s': %v", profile.Name, err)
			continue
		}
		profile.FilePath = path
		if profile.SettingsJSON != "" && !platform.Exists(path) {
			_ = os.MkdirAll(filepath.Dir(path), 0o755)
			if err := os.WriteFile(path, []byte(profile.SettingsJSON), 0o644); err != nil {
				log.Printf("Failed to migrate CLI profile '%s': %v", profile.Name, err)
			} else {
				moved = true
			}
		}
		if platform.Exists(path) {
			if data, err := os.ReadFile(path); err == nil {
				profile.SettingsJSON = string(data)
			}
		}
	}
	return moved
}

// --- Save ---

// fileContents is preferences.json in the format earlier Jean versions
// wrote. Unchanged settings always give identical bytes (issue #917). Profile settings live in
// their own files.
func fileContents(p AppPreferences) ([]byte, error) {
	profiles := make([]CustomCliProfile, len(p.CustomCLIProfiles))
	copy(profiles, p.CustomCLIProfiles)
	for i := range profiles {
		profiles[i].SettingsJSON = ""
		profiles[i].FilePath = ""
	}
	p.CustomCLIProfiles = profiles
	data, err := marshalPretty(p)
	if err != nil {
		return nil, fmt.Errorf("Failed to serialize preferences: %v", err)
	}
	return append(data, '\n'), nil
}

func writePreferencesFile(path string, p AppPreferences) error {
	data, err := fileContents(p)
	if err == nil {
		err = platform.WriteFileAtomically(path, data)
	}
	if err != nil {
		log.Printf("Failed to save preferences file: %v", err)
	}
	return err
}

func validateTheme(theme string) error {
	switch theme {
	case "light", "dark", "system":
		return nil
	}
	return errors.New("Invalid theme: must be 'light', 'dark', or 'system'")
}

// Save backs the save_preferences command.
func Save(ctx context.Context, rt *core.Runtime, p AppPreferences) error {
	if err := validateTheme(p.Theme); err != nil {
		return err
	}
	host, err := normalizeBrowserDefaultHost(p.BrowserDefaultHost)
	if err != nil {
		return err
	}
	p.BrowserDefaultHost = host

	var old *AppPreferences
	if stored, err := Load(rt); err == nil {
		old = &stored
	}
	hooksMu.RLock()
	before, after := beforeSave, afterSave
	hooksMu.RUnlock()
	for _, h := range before {
		if err := h(ctx, rt, old, &p); err != nil {
			return err
		}
	}

	path, err := preferencesPath(rt)
	if err != nil {
		return err
	}
	for _, profile := range p.CustomCLIProfiles {
		if profile.SettingsJSON == "" {
			continue
		}
		if profilePath, err := cliProfilePath(profile.Name); err == nil {
			_ = os.MkdirAll(filepath.Dir(profilePath), 0o755)
			if err := os.WriteFile(profilePath, []byte(profile.SettingsJSON), 0o644); err != nil {
				log.Printf("Failed to write CLI profile '%s': %v", profile.Name, err)
			}
		}
	}

	// Jean MCP is mandatory. Normalize stale clients and hand-edited files.
	p.JeanMCPEnabled = true
	if p.HTTPServerToken == nil || *p.HTTPServerToken == "" {
		token := generateToken()
		p.HTTPServerToken = &token
	}
	if err := writePreferencesFile(path, p); err != nil {
		return err
	}
	for _, h := range after {
		h(ctx, rt, p)
	}
	return nil
}

// generateToken returns 32 random bytes as URL-safe base64 without padding.
func generateToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// --- Patch ---

// Patch backs the patch_preferences command: load from disk, merge the patch on top,
// save. patch keys replace whole top-level fields.
func Patch(ctx context.Context, rt *core.Runtime, patch json.RawMessage) error {
	current, err := Load(rt)
	if err != nil {
		return err
	}
	merged, err := mergePreferencesPatch(current, patch)
	if err != nil {
		return err
	}
	return Save(ctx, rt, merged)
}

// renamedPreferenceKeys maps old keys (the fieldSpec aliases) to current keys. A
// patch from an older client still sends the old key; merged as-is, the object
// would hold both keys and decoding rejects it as a duplicate field.
var renamedPreferenceKeys = map[string]string{
	"selected_gemini_model":     "selected_antigravity_model",
	"gemini_auto_steer_enabled": "antigravity_auto_steer_enabled",
	"gemini_cli_source":         "antigravity_cli_source",
}

func mergePreferencesPatch(current AppPreferences, patch json.RawMessage) (AppPreferences, error) {
	data, err := json.Marshal(current)
	if err != nil {
		return AppPreferences{}, fmt.Errorf("Serialize error: %v", err)
	}
	var base map[string]json.RawMessage
	if err := json.Unmarshal(data, &base); err != nil {
		return AppPreferences{}, fmt.Errorf("Serialize error: %v", err)
	}
	if patchObj, ok := asObject(patch); ok {
		for key, value := range patchObj {
			if renamed, ok := renamedPreferenceKeys[key]; ok {
				key = renamed
			}
			base[key] = value
		}
	}
	merged, err := json.Marshal(base)
	if err != nil {
		return AppPreferences{}, fmt.Errorf("Merge error: %v", err)
	}
	var out AppPreferences
	if err := json.Unmarshal(merged, &out); err != nil {
		return AppPreferences{}, fmt.Errorf("Merge error: %v", err)
	}
	return out, nil
}

// asObject decodes raw when it is a JSON object.
func asObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "{") {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false
	}
	return obj, true
}
