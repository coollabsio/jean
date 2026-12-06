package pi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// ~/.pi/agent/models.json holds PI's custom providers. Jean merges its own
// entries in and never touches unrelated providers or auth.json.

func modelsJSONPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("No home directory found")
	}
	return filepath.Join(home, ".pi", "agent", "models.json"), nil
}

func emptyModelsJSON() map[string]any { return map[string]any{"providers": map[string]any{}} }

// readModelsJSON returns the parsed file. Numbers stay json.Number so a
// rewrite keeps them as written.
func readModelsJSON() (any, error) {
	path, err := modelsJSONPath()
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return emptyModelsJSON(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to read %s: %v", path, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return emptyModelsJSON(), nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("Invalid PI models.json: %v", err)
	}
	return value, nil
}

// writeModelsJSON writes like serde_json::to_string_pretty: sorted keys,
// two-space indent, no HTML escaping, no trailing newline.
func writeModelsJSON(value any) error {
	path, err := modelsJSONPath()
	if err != nil {
		return err
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %v", parent, err)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(value); err != nil {
		return fmt.Errorf("Failed to serialize models.json: %v", err)
	}
	return platform.WriteFileAtomically(path, bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

// modelsFromModelsJSON lists the models of every provider in models.json, in
// key order like Rust's BTreeMap-backed serde_json.
func modelsFromModelsJSON() []ModelInfo {
	root, err := readModelsJSON()
	if err != nil {
		return nil
	}
	rootObj, _ := root.(map[string]any)
	providers, ok := rootObj["providers"].(map[string]any)
	if !ok {
		return nil
	}
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []ModelInfo
	for _, providerID := range names {
		provider, _ := providers[providerID].(map[string]any)
		models, ok := provider["models"].([]any)
		if !ok {
			continue
		}
		for _, m := range models {
			model, _ := m.(map[string]any)
			modelID, ok := model["id"].(string)
			if !ok {
				continue
			}
			label, ok := model["name"].(string)
			if !ok {
				label = modelID
			}
			out = append(out, ModelInfo{ID: providerID + "/" + modelID, Label: fmt.Sprintf("%s (%s)", label, providerID)})
		}
	}
	return out
}

// UpsertProvider mirrors upsert_pi_provider: it writes the profile into
// ~/.pi/agent/models.json under providers.<name>.
func UpsertProvider(profile preferences.PiProviderProfile) error {
	name := strings.TrimSpace(profile.Name)
	switch {
	case name == "":
		return errors.New("Provider name is required")
	case strings.ContainsAny(name, "/ "):
		return errors.New("Provider name must be a single token (no spaces or slashes)")
	case strings.TrimSpace(profile.BaseURL) == "":
		return errors.New("Base URL is required")
	case len(profile.Models) == 0:
		return errors.New("At least one model is required")
	}

	root, err := readModelsJSON()
	if err != nil {
		return err
	}
	rootObj, ok := root.(map[string]any)
	if !ok {
		rootObj = emptyModelsJSON()
	}
	providers, ok := rootObj["providers"].(map[string]any)
	if !ok {
		providers = map[string]any{}
		rootObj["providers"] = providers
	}

	entry := map[string]any{
		"baseUrl": strings.TrimSpace(profile.BaseURL),
		"api":     strings.TrimSpace(profile.API),
	}
	if profile.APIKeyEnv != nil {
		if env := strings.TrimSpace(*profile.APIKeyEnv); env != "" {
			if !strings.HasPrefix(env, "$") {
				env = "$" + env
			}
			entry["apiKey"] = env
		}
	}
	models := []any{}
	for _, m := range profile.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		model := map[string]any{"id": id}
		if m.Name != nil {
			if label := strings.TrimSpace(*m.Name); label != "" {
				model["name"] = label
			}
		}
		models = append(models, model)
	}
	if len(models) == 0 {
		return errors.New("At least one model with a non-empty id is required")
	}
	entry["models"] = models

	providers[name] = entry
	if err := writeModelsJSON(rootObj); err != nil {
		return err
	}
	log.Printf("Upserted PI provider '%s' into models.json", name)
	return nil
}

// DeleteProvider mirrors delete_pi_provider: it removes providers.<name> from
// ~/.pi/agent/models.json when present.
func DeleteProvider(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("Provider name is required")
	}
	root, err := readModelsJSON()
	if err != nil {
		return err
	}
	rootObj, _ := root.(map[string]any)
	providers, ok := rootObj["providers"].(map[string]any)
	if !ok {
		return nil
	}
	if _, found := providers[name]; !found {
		return nil
	}
	delete(providers, name)
	if err := writeModelsJSON(rootObj); err != nil {
		return err
	}
	log.Printf("Deleted PI provider '%s' from models.json", name)
	return nil
}
