package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// magicRequest is one structured magic-prompt one-shot. Rust has one
// dispatcher per operation (generate_pr_content_from_inputs,
// generate_commit_message_once, generate_review, generate_release_notes_content,
// checkpoints::generate_checkpoint_restore_json), each a chain of
// `if backend == X { execute_one_shot_x(...) }` ending in a Claude CLI spawn
// with --json-schema. Here that chain is backend.RunOneShot.
type magicRequest struct {
	backend model.Backend
	prompt  string
	model   string
	schema  string
	dir     string
	effort  string
	// customProfile is the Claude CLI profile (Claude only).
	customProfile string
	claude        backend.ClaudeOneShotOptions
}

// noTools is Claude's `--tools ""`: PR, commit, release-notes and
// checkpoint one-shots run without tools.
func noTools() *string { s := ""; return &s }

// runMagicJSON runs req and returns the JSON object the backend answered.
// A reply that is not valid JSON as a whole goes through the balanced-brace
// extractor Rust uses for PI and Grok (extract_json_object_from_text).
func runMagicJSON(ctx context.Context, rt *core.Runtime, req magicRequest) (string, error) {
	text, err := backend.RunOneShot(ctx, rt, req.backend, backend.OneShotRequest{
		Prompt:            req.prompt,
		Model:             req.model,
		JSONSchema:        req.schema,
		WorkingDir:        req.dir,
		Effort:            req.effort,
		CustomProfileName: req.customProfile,
		Claude:            req.claude,
	})
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(text)
	if trimmed != "" && json.Valid([]byte(trimmed)) {
		return trimmed, nil
	}
	return extractJSONObjectFromText(text)
}

// extractJSONObjectFromText returns the first complete, balanced top-level
// JSON object in text (PI and other CLIs may wrap JSON in prose). It counts
// braces outside string literals. Rust: extract_json_object_from_text.
func extractJSONObjectFromText(text string) (string, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", errors.New("Empty response from backend")
	}
	start, depth := -1, 0
	inString, escaped := false, false
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth == 0 {
				continue
			}
			depth--
			if depth == 0 {
				candidate := trimmed[start : i+1]
				if json.Valid([]byte(candidate)) {
					return candidate, nil
				}
				return "", errors.New("Found JSON-like object but failed to parse")
			}
		}
	}
	return "", errors.New("No valid JSON object found in response")
}
