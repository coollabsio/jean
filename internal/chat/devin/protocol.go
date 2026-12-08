package devin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/chat/acpwire"
)

// Devin-only ACP v1 session helpers. See
// https://agentclientprotocol.com/protocol/v1/session-setup.

// sessionRequest picks session/load for a saved session and session/new
// otherwise. ACP v1 loads only with the loadSession capability; a saved
// session that cannot load is an error, never a silent new conversation.
func sessionRequest(init any, existingID, cwd string) (string, map[string]any, error) {
	params := map[string]any{"cwd": cwd, "mcpServers": []any{}}
	if existingID == "" {
		return "session/new", params, nil
	}
	if !acpwire.IsTrue(acpwire.Pointer(init, "result", "agentCapabilities", "loadSession")) {
		return "", nil, errors.New("Devin ACP cannot load the saved session. Start a new chat session.")
	}
	params["sessionId"] = existingID
	return "session/load", params, nil
}

// cloudReferencePaths resolves the [File: ...] and [Skill: ...] attachment
// markers of a message to absolute paths, because a cloud session cannot
// read Jean's local files. A skill directory resolves to its SKILL.md.
// Directory attachments are refused. Only the exact marker format counts,
// never arbitrary prose.
func cloudReferencePaths(message, cwd string) ([]string, error) {
	const (
		fileSuffix  = " - Use the Read tool to view this file]"
		skillSuffix = " - Read and use this skill to guide your response]"
	)
	paths := []string{}
	markers := strings.Split(message, "[")
	for _, marker := range markers[1:] {
		if strings.HasPrefix(marker, "Directory: ") && strings.Contains(marker, "]") {
			return nil, errors.New("Devin cloud sessions cannot read local directory attachments. Attach individual files instead.")
		}
		var reference, suffix string
		skill := false
		if rest, ok := strings.CutPrefix(marker, "File: "); ok {
			reference, suffix = rest, fileSuffix
		} else if rest, ok := strings.CutPrefix(marker, "Skill: "); ok {
			reference, suffix, skill = rest, skillSuffix, true
		} else {
			continue
		}
		path, _, found := strings.Cut(reference, suffix)
		if !found {
			continue
		}
		if strings.TrimSpace(path) == "" {
			return nil, errors.New("Devin cloud attachment path is empty.")
		}
		path = joinPath(cwd, path)
		if !filepath.IsAbs(path) {
			return nil, errors.New("Devin cloud attachments require an absolute working directory.")
		}
		if skill {
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				path = joinPath(path, "SKILL.md")
			}
		}
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// joinPath joins path to base: an absolute path replaces base, and nothing
// is cleaned.
func joinPath(base, path string) string {
	if filepath.IsAbs(path) || base == "" {
		return path
	}
	if os.IsPathSeparator(base[len(base)-1]) {
		return base + path
	}
	return base + string(filepath.Separator) + path
}
