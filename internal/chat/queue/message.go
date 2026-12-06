package queue

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// A queued message is the frontend's QueuedMessage object, kept as opaque
// JSON (model.Value) in SessionMetadata.queued_messages. This file reads it
// the way Rust reads a serde_json::Value: a field of the wrong type counts as
// absent.

const (
	imageOnlyDefaultPrompt = "Please check this image and tell me what is wrong."
	textOnlyDefaultPrompt  = "Please check the attached text as reference."
)

// queueDefaultAllowedTools matches the frontend's git-scoped default.
var queueDefaultAllowedTools = []string{"Bash(git:*)", "Read", "Glob", "Grep"}

// steerableBackends can take a queued prompt into their live turn.
var steerableBackends = []model.Backend{
	model.BackendCodex, model.BackendOpencode, model.BackendPi, model.BackendGrok, model.BackendClaude,
}

// object parses a queued message; nil when it is not a JSON object.
func object(v model.Value) map[string]any {
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil
	}
	return obj
}

func getStr(v any, key string) (string, bool) {
	obj, _ := v.(map[string]any)
	s, ok := obj[key].(string)
	return s, ok
}

func getBool(v any, key string) (value, ok bool) {
	obj, _ := v.(map[string]any)
	value, ok = obj[key].(bool)
	return value, ok
}

func getArr(v any, key string) []any {
	obj, _ := v.(map[string]any)
	arr, _ := obj[key].([]any)
	return arr
}

// jsonString is a trimmed, non-empty string field. Rust: json_string.
func jsonString(obj map[string]any, key string) *string {
	s, ok := getStr(obj, key)
	if s = strings.TrimSpace(s); !ok || s == "" {
		return nil
	}
	return &s
}

// queuedID is the message's "id" field.
func queuedID(v model.Value) (string, bool) {
	return getStr(object(v), "id")
}

func queuedFilePath(file any) (string, error) {
	rel, ok := getStr(file, "relativePath")
	if !ok {
		rel, ok = getStr(file, "path")
	}
	if !ok {
		return "", fmt.Errorf("pendingFiles item missing relativePath/path")
	}
	if root, ok := getStr(file, "sourceRootPath"); ok {
		return strings.TrimRight(root, "/") + "/" + strings.TrimLeft(rel, "/"), nil
	}
	return rel, nil
}

func appendRefs(message string, refs []string) string {
	joined := strings.Join(refs, "\n")
	if message == "" {
		return joined
	}
	return message + "\n\n" + joined
}

// refLines formats every item of obj[key] with line, failing on the first
// item without a path.
func refLines(obj map[string]any, key string, line func(item any) (string, error)) ([]string, error) {
	var refs []string
	for _, item := range getArr(obj, key) {
		ref, err := line(item)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func pathRef(key, format string) func(item any) (string, error) {
	return func(item any) (string, error) {
		path, ok := getStr(item, "path")
		if !ok {
			return "", fmt.Errorf("%s item missing path", key)
		}
		return fmt.Sprintf(format, path), nil
	}
}

// buildWithRefs is the prompt text with the attachment markers the frontend
// writes. Rust: build_queued_message_with_refs.
func buildWithRefs(obj map[string]any) (string, error) {
	message, _ := getStr(obj, "message")

	files, err := refLines(obj, "pendingFiles", func(file any) (string, error) {
		path, err := queuedFilePath(file)
		if err != nil {
			return "", err
		}
		if dir, _ := getBool(file, "isDirectory"); dir {
			return fmt.Sprintf("[Directory: %s - Use Glob and Read tools to explore this directory]", path), nil
		}
		return fmt.Sprintf("[File: %s - Use the Read tool to view this file]", path), nil
	})
	if err != nil {
		return "", err
	}
	if len(files) > 0 {
		message = appendRefs(message, files)
	}

	skills, err := refLines(obj, "pendingSkills", pathRef("pendingSkills", "[Skill: %s - Read and use this skill to guide your response]"))
	if err != nil {
		return "", err
	}
	if len(skills) > 0 {
		message = appendRefs(message, skills)
	}

	images, err := refLines(obj, "pendingImages", pathRef("pendingImages", "[Image attached: %s - Use the Read tool to view this image]"))
	if err != nil {
		return "", err
	}
	if len(images) > 0 {
		if message == "" {
			message = imageOnlyDefaultPrompt
		}
		message = appendRefs(message, images)
	}

	texts, err := refLines(obj, "pendingTextFiles", pathRef("pendingTextFiles", "[Text file attached: %s - Use the Read tool to view this file]"))
	if err != nil {
		return "", err
	}
	if len(texts) > 0 {
		if message == "" {
			message = textOnlyDefaultPrompt
		}
		message = appendRefs(message, texts)
	}
	return message, nil
}

// isSteerableFor reports whether the message may go into b's live turn: it
// was queued with b selected and without noSteer. A missing backend is the
// Claude default of the frontend, which never steers. Rust:
// queued_message_is_steerable_for_backend.
func isSteerableFor(obj map[string]any, b model.Backend) bool {
	selected, _ := getStr(obj, "backend")
	noSteer, _ := getBool(obj, "noSteer")
	if selected != b.String() || noSteer {
		return false
	}
	for _, s := range steerableBackends {
		if s == b {
			return true
		}
	}
	return false
}

// decodeEnum decodes obj[key] into dst unless it is absent or null.
func decodeEnum[T any](obj map[string]any, key string) (*T, error) {
	raw, ok := obj[key]
	if !ok || raw == nil {
		return nil, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid %s: %v", key, err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("invalid %s: %v", key, err)
	}
	return &v, nil
}

// sendRequest turns a queued message into send_chat_message arguments. The
// settings the message does not carry come from preferences. Rust:
// queued_message_to_send_request.
func sendRequest(rt *core.Runtime, queued model.Value) (backend.SendRequest, error) {
	obj := object(queued)
	message, err := buildWithRefs(obj)
	if err != nil {
		return backend.SendRequest{}, err
	}
	if strings.TrimSpace(message) == "" {
		return backend.SendRequest{}, fmt.Errorf("queued message is empty")
	}
	thinking, err := decodeEnum[model.ThinkingLevel](obj, "thinkingLevel")
	if err != nil {
		return backend.SendRequest{}, err
	}
	effort, err := decodeEnum[model.EffortLevel](obj, "effortLevel")
	if err != nil {
		return backend.SendRequest{}, err
	}

	var prefs *preferences.AppPreferences
	if p, err := preferences.Read(rt); err == nil {
		prefs = &p
	}

	req := backend.SendRequest{
		Message:           message,
		Model:             jsonString(obj, "model"),
		ExecutionMode:     jsonString(obj, "executionMode"),
		ThinkingLevel:     thinking,
		EffortLevel:       effort,
		MCPConfig:         jsonString(obj, "mcpConfig"),
		Backend:           jsonString(obj, "backend"),
		CustomProfileName: jsonString(obj, "customProfileName"),
	}
	if recap, ok := getBool(obj, "includeRecap"); ok {
		req.IncludeRecap = &recap
	}
	if req.CustomProfileName == nil {
		if provider := jsonString(obj, "provider"); provider != nil && prefs != nil && isCustomProvider(*prefs, *provider) {
			req.CustomProfileName = provider
		}
	}

	req.ParallelExecutionPrompt = jsonString(obj, "parallelExecutionPrompt")
	if req.ParallelExecutionPrompt == nil {
		if prefs == nil {
			p := preferences.DefaultParallelExecutionPrompt()
			req.ParallelExecutionPrompt = &p
		} else {
			req.ParallelExecutionPrompt = storedParallelExecutionPrompt(prefs.MagicPrompts.ParallelExecution)
		}
	}

	req.AILanguage = jsonString(obj, "aiLanguage")
	if req.AILanguage == nil && prefs != nil {
		if lang := strings.TrimSpace(prefs.AILanguage); lang != "" {
			req.AILanguage = &lang
		}
	}

	if chrome, ok := getBool(obj, "chromeEnabled"); ok {
		req.ChromeEnabled = &chrome
	} else if prefs != nil {
		req.ChromeEnabled = &prefs.ChromeEnabled
	}

	if allowAll, _ := getBool(obj, "allowAllTools"); !allowAll {
		tools := append([]string(nil), queueDefaultAllowedTools...)
		for _, item := range getArr(obj, "commandAllowedTools") {
			if tool, ok := item.(string); ok && !contains(tools, tool) {
				tools = append(tools, tool)
			}
		}
		req.AllowedTools = tools
	}
	return req, nil
}

func isCustomProvider(prefs preferences.AppPreferences, provider string) bool {
	if provider == "__anthropic__" || provider == "__default__" {
		return false
	}
	for _, p := range prefs.CustomCLIProfiles {
		if p.Name == provider {
			return true
		}
	}
	for _, p := range prefs.CustomCodexProviders {
		if p.Name == provider {
			return true
		}
	}
	return false
}

// storedParallelExecutionPrompt resolves the stored magic prompt: unset is
// the default, blank turns it off. preferences.Read already replaced the
// legacy default with unset. Rust: resolve_stored_parallel_execution_prompt.
func storedParallelExecutionPrompt(stored *string) *string {
	if stored == nil {
		p := preferences.DefaultParallelExecutionPrompt()
		return &p
	}
	trimmed := strings.TrimSpace(*stored)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
