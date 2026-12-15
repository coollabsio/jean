package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

const npmPackage = "@earendil-works/pi-coding-agent"

// The wire structs use snake_case JSON: the shared useCliVersionCheck hook
// reads package_manager / is_default for every CLI.

// CLIStatus is the install status of the PI CLI.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus is the PI login state.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// PathDetection describes a PI install found on PATH.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}

// ReleaseInfo is one PI CLI release.
type ReleaseInfo struct {
	Version    string `json:"version"`
	Prerelease bool   `json:"prerelease"`
}

// ModelInfo is one PI model.
type ModelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"is_default"`
}

// PI CLI commands.
func init() {
	core.Register("check_pi_cli_installed", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkInstalled(rt), nil
	})
	core.Register("detect_pi_in_path", func(context.Context, *core.Runtime, json.RawMessage) (any, error) {
		return detectInPath(), nil
	})
	core.Register("check_pi_cli_auth", func(context.Context, *core.Runtime, json.RawMessage) (any, error) {
		return checkAuth(), nil
	})
	core.Register("list_pi_models", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return listModels(rt), nil
	})
	core.Register("get_available_pi_versions", func(ctx context.Context, _ *core.Runtime, _ json.RawMessage) (any, error) {
		return availableVersions(ctx)
	})
	core.Register("check_pi_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromField[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return versionExists(ctx, version)
	})
	core.Register("install_pi_cli", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromFieldOpt[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return nil, install(rt, version)
	})
	core.Register("uninstall_pi_cli", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return nil, uninstall(rt)
	})
	core.Register("upsert_pi_provider", func(_ context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		profile, err := fromField[preferences.PiProviderProfile](raw, "profile")
		if err != nil {
			return nil, err
		}
		return nil, UpsertProvider(profile)
	})
	core.Register("delete_pi_provider", func(_ context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		name, err := fromField[string](raw, "name")
		if err != nil {
			return nil, err
		}
		return nil, DeleteProvider(name)
	})
}

// ParseVersion returns the first whitespace-separated
// word of stdout, then stderr, that contains a digit, without a leading "v".
// It returns "" when there is none.
func ParseVersion(stdout, stderr []byte) string {
	words := append(strings.Fields(string(stdout)), strings.Fields(string(stderr))...)
	for _, word := range words {
		if strings.ContainsAny(word, "0123456789") {
			return strings.TrimLeft(word, "v")
		}
	}
	return ""
}

// agentSettledMinVersion is the first PI release that emits the RPC
// agent_settled event.
var agentSettledMinVersion = []uint32{0, 80, 4}

// VersionEmitsAgentSettled reports whether PI version emits agent_settled
// (0.80.4 and later). An unknown version ("") counts as older, so Jean never
// waits for an event that does not come.
func VersionEmitsAgentSettled(version string) bool {
	return version != "" && compareSemver(semverParts(version), agentSettledMinVersion) >= 0
}

// semverParts splits a version on '.' and '-' into numbers, so 0.10.0
// orders after 0.9.0. Pieces that are not u32 numbers count as 0.
func semverParts(version string) []uint32 {
	pieces := strings.Split(strings.ReplaceAll(version, "-", "."), ".")
	parts := make([]uint32, len(pieces))
	for i, piece := range pieces {
		if n, err := strconv.ParseUint(strings.TrimPrefix(piece, "+"), 10, 32); err == nil {
			parts[i] = uint32(n)
		}
	}
	return parts
}

func compareSemver(a, b []uint32) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return len(a) - len(b)
}

func formatProvider(provider string) string {
	switch strings.ToLower(provider) {
	case "openai":
		return "OpenAI"
	case "openai-codex":
		return "OpenAI Codex"
	case "openrouter":
		return "OpenRouter"
	case "anthropic":
		return "Anthropic"
	}
	return joinTokens(strings.ToLower(provider), "-")
}

func formatToken(token string) string {
	switch strings.ToLower(token) {
	case "gpt":
		return "GPT"
	case "codex":
		return "Codex"
	case "spark":
		return "Spark"
	case "mini":
		return "Mini"
	case "sonnet":
		return "Sonnet"
	case "opus":
		return "Opus"
	case "haiku":
		return "Haiku"
	}
	if strings.Trim(token, "0123456789.") == "" {
		return token
	}
	first, size := utf8.DecodeRuneInString(token)
	return string(unicode.ToUpper(first)) + token[size:]
}

// joinTokens formats the non-empty pieces of s split on any rune in seps.
func joinTokens(s, seps string) string {
	pieces := strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(seps, r) })
	for i, piece := range pieces {
		pieces[i] = formatToken(piece)
	}
	return strings.Join(pieces, " ")
}

func formatModelLabel(provider, model string) string {
	return fmt.Sprintf("%s (%s)", joinTokens(model, "-_:"), formatProvider(provider))
}

// parseModels reads `pi --list-models` rows ("<provider> <model> ...") from
// stdout and stderr. The first model is the default; listModels replaces it
// with Pi's configured default when that model is listed.
func parseModels(stdout, stderr []byte) []ModelInfo {
	models := []ModelInfo{}
	for _, line := range append(splitLines(stdout), splitLines(stderr)...) {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if line == "" || strings.HasPrefix(lower, "warning:") || strings.HasPrefix(lower, "error:") || strings.HasPrefix(lower, "no models ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		provider, model := fields[0], fields[1]
		if strings.EqualFold(provider, "provider") || strings.EqualFold(model, "model") {
			continue
		}
		models = append(models, ModelInfo{ID: provider + "/" + model, Label: formatModelLabel(provider, model)})
	}
	if len(models) > 0 {
		models[0].IsDefault = true
	}
	return models
}

// splitLines splits on \n, dropping a trailing \r and a final empty line.
func splitLines(b []byte) []string {
	s := string(b)
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// defaultModels keeps the legacy sonnet default for an unavailable CLI.
func defaultModels() []ModelInfo {
	ids := []string{"sonnet", "sonnet:high", "opus", "haiku"}
	models := make([]ModelInfo, len(ids))
	for i, id := range ids {
		label := strings.NewReplacer("-", " ", "_", " ", ":", " ").Replace(id)
		models[i] = ModelInfo{ID: id, Label: label, IsDefault: id == "sonnet"}
	}
	return models
}

var authEnvKeys = []string{
	"ANTHROPIC_API_KEY",
	"OPENAI_API_KEY",
	"GOOGLE_API_KEY",
	"GEMINI_API_KEY",
	"OPENROUTER_API_KEY",
}

// authScript checks PI credentials inside WSL. It reads only the allowlisted
// environment keys and never evals anything.
func authScript() string {
	return `auth="$HOME/.pi/agent/auth.json"; ` +
		`if [ -s "$auth" ] && [ "$(tr -d '[:space:]' < "$auth")" != '{}' ]; then exit 0; fi; ` +
		`for key in ` + strings.Join(authEnvKeys, " ") + `; do ` +
		`[ -n "$(printenv "$key")" ] && exit 0; ` +
		`done; exit 1`
}

func hostAuthExists() bool {
	if home, err := os.UserHomeDir(); err == nil {
		data, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "auth.json"))
		if contents := strings.TrimSpace(string(data)); err == nil && contents != "" && contents != "{}" {
			return true
		}
	}
	for _, key := range authEnvKeys {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func authExists() bool {
	if wsl := platform.GetWSLConfig(); runtime.GOOS == "windows" && wsl.Enabled {
		return platform.SilentCommand("wsl.exe", "-d", wsl.Distro, "--exec", "bash", "-lc", authScript()).Run() == nil
	}
	return hostAuthExists()
}

func checkAuth() AuthStatus {
	if authExists() {
		return AuthStatus{Authenticated: true}
	}
	msg := "Not authenticated. Run `pi` and use /login, or configure a provider API key."
	return AuthStatus{Error: &msg}
}

// versionOf runs `<path> --version` in the login environment and parses
// stdout or stderr. It returns "" when the command fails.
func versionOf(path string) string {
	stdout, stderr, ok := run(platform.WSLResolvedCLICommand(path, "", "--version"))
	if !ok {
		return ""
	}
	return ParseVersion(stdout, stderr)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	path := ResolveBinary(rt)
	if !platform.ResolvedCLIExists(path) {
		return CLIStatus{}
	}
	return CLIStatus{Installed: true, Version: core.OptionalString(versionOf(path)), Path: &path}
}

func detectInPath() PathDetection {
	path, ok := findInPath()
	if !ok {
		return PathDetection{}
	}
	var packageManager string
	if wsl := platform.GetWSLConfig(); runtime.GOOS == "windows" && wsl.Enabled {
		packageManager = platform.WSLDetectPackageManager(path)
	} else {
		packageManager = platform.DetectPackageManager(path)
	}
	return PathDetection{Found: true, Path: &path, Version: core.OptionalString(versionOf(path)), PackageManager: core.OptionalString(packageManager)}
}

func listModels(rt *core.Runtime) []ModelInfo {
	path := ResolveBinary(rt)
	if !platform.ResolvedCLIExists(path) {
		return defaultModels()
	}
	stdout, stderr, ok := run(platform.WSLResolvedCLICommand(path, "", "--list-models"))
	if !ok {
		return defaultModels()
	}
	models := parseModels(stdout, stderr)
	if len(models) == 0 {
		models = defaultModels()
	}
	// Merge Jean-managed custom providers from models.json so the picker
	// shows configured models even when the active auth provider differs.
	for _, model := range modelsFromModelsJSON() {
		if !containsModel(models, model.ID) {
			models = append(models, model)
		}
	}
	markConfiguredDefault(models)
	return models
}

// markConfiguredDefault makes the model that Pi starts with (defaultProvider
// and defaultModel in ~/.pi/agent/settings.json) the default. Pi sorts
// --list-models by provider and has no default marker, so without this the
// first row wins (issue #1023). Models stay unchanged when the setting is
// absent or names a model that is not listed.
func markConfiguredDefault(models []ModelInfo) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "settings.json"))
	if err != nil {
		return
	}
	var settings struct {
		DefaultProvider string `json:"defaultProvider"`
		DefaultModel    string `json:"defaultModel"`
	}
	if json.Unmarshal(raw, &settings) != nil || settings.DefaultProvider == "" || settings.DefaultModel == "" {
		return
	}
	id := settings.DefaultProvider + "/" + settings.DefaultModel
	if !containsModel(models, id) {
		return
	}
	for i := range models {
		models[i].IsDefault = models[i].ID == id
	}
}

func containsModel(models []ModelInfo, id string) bool {
	for _, m := range models {
		if m.ID == id {
			return true
		}
	}
	return false
}

func install(rt *core.Runtime, version *string) error {
	npm, err := appcmds.RequireNPM("PI CLI")
	if err != nil {
		return err
	}
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Failed to create PI CLI dir: %v", err)
	}
	pkg := npmPackage
	if version != nil && strings.TrimSpace(*version) != "" {
		pkg = npmPackage + "@" + *version
	}
	cmd := platform.HostCLICommand(npm, "", "install", "--prefix", dir, "--ignore-scripts", pkg)
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return errors.New("npm install for PI failed")
		}
		return fmt.Errorf("Failed to run npm install for PI: %v", err)
	}
	exposeManagedCLI("pi", cliBinaryPath(rt))
	return nil
}

func uninstall(rt *core.Runtime) error {
	dir := cliDir(rt)
	if _, err := os.Stat(dir); err != nil {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove PI CLI directory: %v", err)
	}
	return nil
}

// exposeManagedCLI links the Jean-managed binary into the user's PATH.
func exposeManagedCLI(tool, binary string) {
	if _, err := platform.EnsureManagedCLILink(tool, binary); err != nil {
		log.Printf("Failed to expose Jean-managed %s CLI: %v", tool, err)
	}
}

// run runs cmd and captures its output: ok is false when the process could
// not start or exited non-zero.
func run(cmd *exec.Cmd) (stdout, stderr []byte, ok bool) {
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	return out.Bytes(), errOut.Bytes(), err == nil
}

// fromField decodes the required argument key. Absent is "Missing field: key";
// null or a wrong type is "Invalid field 'key': ...".
func fromField[T any](raw json.RawMessage, key string) (T, error) {
	var zero T
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	v, ok := obj[key]
	if !ok {
		return zero, fmt.Errorf("Missing field: %s", key)
	}
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return zero, fmt.Errorf("Invalid field '%s': invalid type: null", key)
	}
	var out T
	if err := json.Unmarshal(v, &out); err != nil {
		return zero, fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return out, nil
}

// fromFieldOpt decodes the optional argument key: missing or null is nil.
func fromFieldOpt[T any](raw json.RawMessage, key string) (*T, error) {
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	v, ok := obj[key]
	if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return nil, nil
	}
	var out T
	if err := json.Unmarshal(v, &out); err != nil {
		return nil, fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return &out, nil
}
