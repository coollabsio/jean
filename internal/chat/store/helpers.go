package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Helpers that storage and the run log call. They are exported because the
// backends and the orchestrator call them too.

// EmitSessionsCacheInvalidation tells every client to refetch sessions.
func EmitSessionsCacheInvalidation(rt *core.Runtime) {
	rt.EmitCacheInvalidation("sessions")
}

var (
	imagePathRe    = regexp.MustCompile(`\[Image attached: (.+?) - Use the Read tool to view this image\]`)
	textFilePathRe = regexp.MustCompile(`\[Text file attached: (.+?) - Use the Read tool to view this file\]`)
)

// ExtractImagePaths returns the pasted image paths in a prompt
// ("[Image attached: <path> - Use the Read tool to view this image]").
func ExtractImagePaths(content string) []string { return captures(imagePathRe, content) }

// ExtractTextFilePaths returns the pasted text file paths in a prompt
// ("[Text file attached: <path> - Use the Read tool to view this file]").
func ExtractTextFilePaths(content string) []string { return captures(textFilePathRe, content) }

func captures(re *regexp.Regexp, content string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(content, -1) {
		out = append(out, m[1])
	}
	return out
}

// backendByExactName maps a stored backend name to a Backend. Unlike
// model.ParseBackend it is case-sensitive and knows no aliases.
func backendByExactName(name string) (model.Backend, bool) {
	for _, b := range model.Backends {
		if b.String() == name {
			return b, true
		}
	}
	return model.BackendClaude, false
}

// ResolveDefaultBackend is the backend a new session gets: the project's
// default_backend (non-folder projects), else the preferences'
// default_backend, else Claude. It reads preferences.json directly and never
// writes.
func ResolveDefaultBackend(rt *core.Runtime, worktreeID *string) model.Backend {
	resolved := model.BackendClaude
	if data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json")); err == nil {
		var prefs preferences.AppPreferences
		if json.Unmarshal(data, &prefs) == nil {
			if b, ok := backendByExactName(prefs.DefaultBackend); ok {
				resolved = b
			}
		}
	}
	if worktreeID == nil {
		return resolved
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return resolved
	}
	if project := data.ProjectForWorktree(*worktreeID); project != nil && !project.IsFolder && project.DefaultBackend != nil {
		if b, ok := backendByExactName(*project.DefaultBackend); ok {
			resolved = b
		}
	}
	return resolved
}

// BackendDisabled reports whether the user disabled b in Settings
// (preferences' disabled_backends). It reads preferences.json directly and
// never writes.
func BackendDisabled(rt *core.Runtime, b model.Backend) bool {
	data, err := os.ReadFile(filepath.Join(rt.DataDir, "preferences.json"))
	if err != nil {
		return false
	}
	var prefs preferences.AppPreferences
	if json.Unmarshal(data, &prefs) != nil {
		return false
	}
	return slices.Contains(prefs.DisabledBackends, b.String())
}

// CursorBuildAvailable reports whether Cursor Build mode can run: it needs
// the Cursor sandbox, which native Windows without WSL lacks.
func CursorBuildAvailable() bool {
	return runtime.GOOS != "windows" || platform.GetWSLConfig().Enabled
}

// ValidateExecutionPolicy checks that the backend supports a permission
// policy.
func ValidateExecutionPolicy(mode string, backend model.Backend) error {
	supported := false
	switch mode {
	case "plan", "yolo":
		supported = true
	case "build":
		supported = backend != model.BackendCursor || CursorBuildAvailable()
	case "supervised":
		switch backend {
		case model.BackendClaude, model.BackendCodex, model.BackendOpencode, model.BackendGrok, model.BackendKimi:
			supported = true
		}
	case "auto":
		switch backend {
		case model.BackendClaude, model.BackendCodex, model.BackendGrok, model.BackendKimi:
			supported = true
		}
	}
	if !supported {
		return fmt.Errorf("Permission policy '%s' is not supported by this backend. Select Plan or a supported permission policy.", mode)
	}
	return nil
}

// ImplementExecutionPolicy is the new-session policy, which never selects
// Plan: the policy when the backend supports it, else the first supported of
// build, yolo, supervised, auto.
func ImplementExecutionPolicy(policy string, backend model.Backend) string {
	if policy != "plan" && ValidateExecutionPolicy(policy, backend) == nil {
		return policy
	}
	for _, candidate := range []string{"build", "yolo", "supervised", "auto"} {
		if ValidateExecutionPolicy(candidate, backend) == nil {
			return candidate
		}
	}
	return "yolo"
}

// DefaultExecutionPolicy is the workflow policy of a new session: Supervised
// for server projects, else the preferences default (nil = Full access),
// passed through ImplementExecutionPolicy.
func DefaultExecutionPolicy(rt *core.Runtime, worktreeID string, backend model.Backend, preferencesDefault *string) string {
	policy := "yolo"
	if projects.IsServerWorktree(rt, worktreeID) {
		policy = "supervised"
	} else if preferencesDefault != nil {
		policy = *preferencesDefault
	}
	return ImplementExecutionPolicy(policy, backend)
}

// Model-ID families. A model ID's prefix names its
// backend; Codex IDs contain "codex" or start with "gpt-".

func IsOpencodeModel(m string) bool    { return strings.HasPrefix(m, "opencode/") }
func IsCursorModel(m string) bool      { return strings.HasPrefix(m, "cursor/") }
func IsPiModel(m string) bool          { return strings.HasPrefix(m, "pi/") }
func IsGrokModel(m string) bool        { return strings.HasPrefix(m, "grok/") }
func IsKimiModel(m string) bool        { return strings.HasPrefix(m, "kimi/") }
func IsDevinModel(m string) bool       { return strings.HasPrefix(m, "devin/") }
func IsAntigravityModel(m string) bool { return strings.HasPrefix(m, "antigravity/") }
func IsMuseModel(m string) bool        { return strings.HasPrefix(m, "muse/") }
func IsKiroModel(m string) bool        { return strings.HasPrefix(m, "kiro/") }
func IsCopilotModel(m string) bool     { return strings.HasPrefix(m, "copilot/") }

// IsCodexModel reports a Codex model: "codex" in the ID or a "gpt-" prefix,
// and no other backend's prefix.
func IsCodexModel(m string) bool {
	return !IsOpencodeModel(m) && !IsCursorModel(m) && !IsPiModel(m) && !IsGrokModel(m) &&
		!IsKimiModel(m) && !IsDevinModel(m) && !IsKiroModel(m) && !IsCopilotModel(m) && (strings.Contains(m, "codex") || strings.HasPrefix(m, "gpt-"))
}
