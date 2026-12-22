package grok

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/platform"
)

// withContextUsage adds the context size that Grok keeps in the session's
// signals.json. ACP reports no usable token counts, so this can be the only
// usage of a run. It returns usage unchanged when the file has none.
func withContextUsage(usage *model.UsageData, sessionID string) *model.UsageData {
	tokens, window := readContextSignals(grokHome(), sessionID)
	if tokens == 0 {
		return usage
	}
	out := model.UsageData{}
	if usage != nil {
		out = *usage
	}
	out.ContextTokens, out.ContextWindow = tokens, window
	return &out
}

// runContext is store.BackendLog.Context. signals.json holds the current size
// of the Grok session, which is that of its latest run.
func runContext(metadata *model.SessionMetadata, run *model.RunEntry) (tokens, window uint64) {
	id := run.GrokSessionID
	if id == nil {
		id = metadata.GrokSessionID
	}
	if id == nil {
		return 0, 0
	}
	return readContextSignals(grokHome(), *id)
}

// grokHome is the directory where the Grok CLI keeps its sessions. In WSL mode
// the CLI runs inside the distro, so it is read through its UNC path.
func grokHome() string {
	if wsl := platform.GetWSLConfig(); runtime.GOOS == "windows" && wsl.Enabled {
		home, err := platform.GetWSLHomeDir(wsl.Distro)
		if err != nil {
			return ""
		}
		return wslGrokHome(home, wsl.Distro)
	}
	if dir := os.Getenv("GROK_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".grok")
}

// wslGrokHome is the Windows path of .grok under a distro home directory.
func wslGrokHome(home, distro string) string {
	return platform.WSLToWinPath(strings.TrimSuffix(home, "/")+"/.grok", distro)
}

// readContextSignals reads sessions/<encoded cwd>/<session id>/signals.json.
func readContextSignals(home, sessionID string) (tokens, window uint64) {
	if home == "" || sessionID == "" || strings.ContainsAny(sessionID, `/\*?[`) {
		return 0, 0
	}
	paths, err := filepath.Glob(filepath.Join(home, "sessions", "*", sessionID, "signals.json"))
	if err != nil || len(paths) == 0 {
		return 0, 0
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		return 0, 0
	}
	var signals struct {
		Tokens uint64 `json:"contextTokensUsed"`
		Window uint64 `json:"contextWindowTokens"`
	}
	if json.Unmarshal(data, &signals) != nil {
		return 0, 0
	}
	return signals.Tokens, signals.Window
}
