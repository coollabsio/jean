package sessions

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// GetSessionDebugInfo returns a session's storage paths, run log files and
// total usage, for debugging and "reveal in Finder".
func GetSessionDebugInfo(rt *core.Runtime, worktreeID, sessionID string) (model.SessionDebugInfo, error) {
	if !validSessionID(sessionID) {
		return model.SessionDebugInfo{}, fmt.Errorf("Invalid session ID: %s", sessionID)
	}
	sessionsFile, err := store.IndexPath(rt, worktreeID)
	if err != nil {
		return model.SessionDebugInfo{}, err
	}
	runsDir, err := store.DataDir(rt)
	if err != nil {
		return model.SessionDebugInfo{}, err
	}
	sessions, err := store.LoadSessions(rt, worktreeID)
	if err != nil {
		return model.SessionDebugInfo{}, err
	}
	session := sessions.FindSession(sessionID)
	if session == nil {
		session = &model.Session{}
	}

	sessionDir, err := store.SessionDir(rt, sessionID)
	if err != nil {
		return model.SessionDebugInfo{}, err
	}
	var manifest *string
	if metadataPath := filepath.Join(sessionDir, "metadata.json"); platform.Exists(metadataPath) {
		manifest = &metadataPath
	}
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return model.SessionDebugInfo{}, err
	}

	files := []model.RunLogFileInfo{}
	var total model.UsageData
	if metadata != nil {
		for _, run := range metadata.Runs {
			path := filepath.Join(sessionDir, run.RunID+".jsonl")
			if !platform.Exists(path) {
				continue
			}
			files = append(files, model.RunLogFileInfo{
				RunID:              run.RunID,
				Path:               path,
				Status:             run.Status,
				UserMessagePreview: preview(run.UserMessage),
				Usage:              run.Usage,
			})
			if u := run.Usage; u != nil {
				total.InputTokens += u.InputTokens
				total.OutputTokens += u.OutputTokens
				total.CacheReadInputTokens += u.CacheReadInputTokens
				total.CacheCreationInputTokens += u.CacheCreationInputTokens
				if u.CostUSD != nil {
					cost := *u.CostUSD
					if total.CostUSD != nil {
						cost += *total.CostUSD
					}
					total.CostUSD = &cost
				}
			}
		}
	}

	return model.SessionDebugInfo{
		AppDataDir:           rt.DataDir,
		SessionsFile:         sessionsFile,
		RunsDir:              runsDir,
		ManifestFile:         manifest,
		ClaudeSessionID:      session.ClaudeSessionID,
		CursorChatID:         session.CursorChatID,
		PiSessionID:          session.PiSessionID,
		GrokSessionID:        session.GrokSessionID,
		KimiSessionID:        session.KimiSessionID,
		DevinSessionID:       session.DevinSessionID,
		AntigravitySessionID: session.AntigravitySessionID,
		MuseSessionID:        session.MuseSessionID,
		KiroSessionID:        session.KiroSessionID,
		CopilotSessionID:     session.CopilotSessionID,
		ClaudeJSONLFile:      claudeJSONLFile(session.ClaudeSessionID),
		RunLogFiles:          files,
		TotalUsage:           total,
	}, nil
}

// preview keeps a user message under 50 characters (47 plus "...").
func preview(message string) string {
	runes := []rune(message)
	if len(runes) > 50 {
		return string(runes[:47]) + "..."
	}
	return message
}

// claudeJSONLFile finds Claude CLI's own transcript,
// ~/.claude/projects/<project>/<session-id>.jsonl.
func claudeJSONLFile(sessionID *string) *string {
	if sessionID == nil || !validSessionID(*sessionID) {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(home, ".claude", "projects"))
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(home, ".claude", "projects", entry.Name(), *sessionID+".jsonl")
		if platform.Exists(path) {
			return &path
		}
	}
	return nil
}
