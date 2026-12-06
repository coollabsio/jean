package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Prompts sent for a queued message with attachments and no text. Rust:
// commands::IMAGE_ONLY_DEFAULT_PROMPT / TEXT_ONLY_DEFAULT_PROMPT.
const (
	imageOnlyDefaultPrompt = "Please check this image and tell me what is wrong."
	textOnlyDefaultPrompt  = "Please check the attached text as reference."
)

// steerTurn injects input into the session's live turn with turn/steer,
// writes steered_user_message to the run log so the transcript keeps the
// text between the surrounding tool calls, and emits chat:steered. A queued
// message sends its attachments as structured input; req.Text is the
// display text. Rust: steer_codex_turn / steer_input_into_codex_turn.
func steerTurn(_ context.Context, rt *core.Runtime, req backend.SteerRequest) error {
	var input []any
	if len(req.Queued) > 0 && string(req.Queued) != "null" {
		queued, err := jv.Decode(req.Queued)
		if err != nil {
			return err
		}
		if input, err = steerInputFromQueuedMessage(queued); err != nil {
			return err
		}
	} else {
		input = []any{textInput(req.Text)}
	}

	threadID, turnID, ok := registry.CodexTurn(req.SessionID)
	if !ok {
		return fmt.Errorf("No active Codex turn for session: %s", req.SessionID)
	}
	// Registered with an empty turn id before turn/started: too early.
	if turnID == "" {
		return errors.New("Codex turn not started yet")
	}
	metadata, err := store.LoadMetadata(rt, req.SessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("No metadata found for session: %s", req.SessionID)
	}
	runID := ""
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		if metadata.Runs[i].Status == model.RunRunning {
			runID = metadata.Runs[i].RunID
			break
		}
	}
	if runID == "" {
		return fmt.Errorf("No running run for session: %s", req.SessionID)
	}

	if _, err := server.SendRequest("turn/steer", buildTurnSteerParamsWithInput(threadID, turnID, input)); err != nil {
		return err
	}

	if writer, err := store.ResumeRunLogWriter(rt, req.SessionID, runID); err != nil {
		log.Printf("Failed to open run log for steered message: %v", err)
	} else {
		line := jv.Marshal(map[string]any{"type": "steered_user_message", "text": req.Text})
		if err := writer.WriteLine(line); err != nil {
			log.Printf("Failed to persist steered message for session %s: %v", req.SessionID, err)
		}
		writer.Close()
	}
	backend.NewEvents(rt, req.SessionID, req.WorktreeID).Steered(req.Text)
	return nil
}

func textInput(text string) map[string]any {
	return map[string]any{"type": "text", "text": text, "text_elements": []any{}}
}

// lastPathSegment is Rust's path.rsplit('/').next().
func lastPathSegment(path string) string {
	return path[strings.LastIndex(path, "/")+1:]
}

// queuedFilePath is the attached file's path, under its source root when
// it came from another worktree. Rust: commands::queued_file_path.
func queuedFilePath(file any) (string, error) {
	relative, ok := jv.Str(file, "relativePath")
	if !ok {
		if relative, ok = jv.Str(file, "path"); !ok {
			return "", errors.New("pendingFiles item missing relativePath/path")
		}
	}
	if root, ok := jv.Str(file, "sourceRootPath"); ok {
		return strings.TrimRight(root, "/") + "/" + strings.TrimLeft(relative, "/"), nil
	}
	return relative, nil
}

func queuedMessageBasePrompt(queued any) string {
	message := jv.StrOr(queued, "message", "")
	if message == "" && len(jv.Arr(queued, "pendingImages")) > 0 {
		message = imageOnlyDefaultPrompt
	}
	if message == "" && len(jv.Arr(queued, "pendingTextFiles")) > 0 {
		message = textOnlyDefaultPrompt
	}
	return message
}

// steerInputFromQueuedMessage turns a queued message into turn/steer input
// items: its text, then file mentions, skills, local images and text-file
// mentions. Rust: codex_steer_input_from_queued_message.
func steerInputFromQueuedMessage(queued any) ([]any, error) {
	var input []any
	if message := queuedMessageBasePrompt(queued); strings.TrimSpace(message) != "" {
		input = append(input, textInput(message))
	}
	for _, file := range jv.Arr(queued, "pendingFiles") {
		path, err := queuedFilePath(file)
		if err != nil {
			return nil, err
		}
		name := path
		source, ok := jv.Str(file, "relativePath")
		if !ok {
			source, ok = jv.Str(file, "path")
		}
		if ok {
			if segment := lastPathSegment(source); segment != "" {
				name = segment
			}
		}
		input = append(input, map[string]any{"type": "mention", "name": name, "path": path})
	}
	for _, skill := range jv.Arr(queued, "pendingSkills") {
		path, ok := jv.Str(skill, "path")
		if !ok {
			return nil, errors.New("pendingSkills item missing path")
		}
		name, _ := jv.Str(skill, "name")
		if name == "" {
			name = lastPathSegment(path)
		}
		input = append(input, map[string]any{"type": "skill", "name": name, "path": path})
	}
	for _, image := range jv.Arr(queued, "pendingImages") {
		path, ok := jv.Str(image, "path")
		if !ok {
			return nil, errors.New("pendingImages item missing path")
		}
		input = append(input, map[string]any{"type": "localImage", "path": path})
	}
	for _, textFile := range jv.Arr(queued, "pendingTextFiles") {
		path, ok := jv.Str(textFile, "path")
		if !ok {
			return nil, errors.New("pendingTextFiles item missing path")
		}
		name, _ := jv.Str(textFile, "filename")
		if name == "" {
			name = lastPathSegment(path)
		}
		input = append(input, map[string]any{"type": "mention", "name": name, "path": path})
	}
	if len(input) == 0 {
		return nil, errors.New("queued message is empty")
	}
	return input, nil
}

// codexSkillsList asks the app-server which skills are enabled for cwd,
// plugin skills included (projects.CodexSkillsList). Rust:
// list_codex_skills_from_app_server.
func codexSkillsList(rt *core.Runtime, cwd string) (json.RawMessage, error) {
	if err := server.EnsureRunning(rt); err != nil {
		return nil, err
	}
	response, err := server.SendRequest("skills/list", map[string]any{"cwds": []any{cwd}, "forceReload": true})
	server.ReleaseUsage()
	if err != nil {
		return nil, err
	}
	return json.RawMessage(jv.Marshal(response)), nil
}
