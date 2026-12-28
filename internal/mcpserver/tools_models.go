package mcpserver

import (
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/preferences"
)

// list_models: the installed, enabled backends and their model ids.

// Claude and Codex have no list command. These are modelOptions and
// codexModelOptions of src/types/preferences.ts;
// TestBundledModelsMatchTheFrontend keeps them equal.
var bundledModels = map[string][]string{
	"claude": {
		"claude-opus-5-6", "claude-sonnet-5-6", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5",
		"claude-fable-5-2", "claude-fable-5-1", "claude-fable-5", "claude-opus-5", "claude-sonnet-5",
		"claude-opus-4-8[1m]", "claude-opus-4-8", "claude-opus-4-7[1m]", "claude-opus-4-7",
		"claude-opus-4-6[1m]", "claude-sonnet-4-6[1m]", "claude-opus-4-6", "claude-sonnet-4-6",
		"claude-opus-4-5-20251101", "claude-haiku-4-5", "haiku",
	},
	"codex": {
		"gpt-6.3-astra", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.1-sol", "gpt-6.1-terra",
		"gpt-6-astra", "gpt-6-sol", "gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna",
		"gpt-5.5", "gpt-5.4", "gpt-5.4-mini", "gpt-5.3", "gpt-5.3-codex", "gpt-5.2-codex",
		"gpt-5.1-codex-max", "gpt-5.2", "gpt-5.1-codex-mini",
	},
}

// modelsPerBackend caps each list when no backend is named: OpenCode alone
// can list hundreds.
const modelsPerBackend = 25

func init() {
	registerTools(map[string]toolFunc{"list_models": listModels})
}

func listModels(c *call) (any, error) {
	only := ""
	if raw := c.args.optionalStr("backend"); raw != "" {
		var err error
		if only, err = normalizeBackendName(raw); err != nil {
			return nil, err
		}
	}
	prefs, err := preferences.Load(c.rt)
	if err != nil {
		return nil, internalErr("%s", err.Error())
	}
	rows := make([]any, len(model.Backends))
	var wg sync.WaitGroup
	for i, b := range model.Backends {
		name := b.String()
		if _, err := normalizeBackendName(name); err != nil || (only != "" && only != name) || backend.CheckEnabled(c.rt, b) != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, err := dispatch(c.ctx, c.rt, "check_"+name+"_cli_installed", map[string]any{})
			if err != nil || field(status, "installed") != true {
				return
			}
			row := map[string]any{"backend": name, "defaultModel": backend.DefaultModelForBackend(b, &prefs)}
			ids, err := backendModels(c, name, prefs)
			if err != nil {
				row["error"] = err.Error()
			}
			if only == "" && len(ids) > modelsPerBackend {
				row["omitted"] = len(ids) - modelsPerBackend
				ids = ids[:modelsPerBackend]
			}
			row["models"] = ids
			rows[i] = row
		}()
	}
	wg.Wait()
	backends := []any{}
	for _, row := range rows {
		if row != nil {
			backends = append(backends, row)
		}
	}
	return map[string]any{"backends": backends}, nil
}

func backendModels(c *call, name string, prefs preferences.AppPreferences) ([]string, error) {
	if bundled, ok := bundledModels[name]; ok {
		ids := []string{}
		if name == "claude" {
			ids = append(ids, prefs.CustomClaudeModels...)
		}
		return append(ids, bundled...), nil
	}
	listed, err := dispatch(c.ctx, c.rt, "list_"+name+"_models", map[string]any{})
	ids := []string{}
	// Jean picks a run's backend from the model id, so these need the same
	// prefix as in the model picker.
	prefix := ""
	switch name {
	case "cursor", "pi", "commandcode", "grok", "kimi", "antigravity":
		prefix = name + "/"
	}
	items, _ := listed.([]any)
	for _, item := range items {
		// OpenCode lists plain ids, the others objects.
		id, ok := item.(string)
		if !ok {
			id, ok = field(item, "id").(string)
		}
		if ok {
			ids = append(ids, prefix+strings.TrimPrefix(id, prefix))
		}
	}
	return ids, err
}
