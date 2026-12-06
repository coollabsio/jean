package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/coollabsio/jean/internal/core"
)

// get_jean_config / save_jean_config: the project's jean.json
// (projects/commands.rs, git::read_jean_config).

func init() {
	core.CommandRequired("get_jean_config", []string{"project_path"}, getJeanConfig)
	core.CommandRequired("save_jean_config", []string{"project_path", "config"}, saveJeanConfig)
}

type gopProjectPathArgs struct {
	ProjectPath string `json:"projectPath"`
}

// ReadJeanConfig reads <dir>/jean.json; nil when absent or unreadable.
func ReadJeanConfig(dir string) *JeanConfig {
	content, err := os.ReadFile(filepath.Join(dir, "jean.json"))
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("Failed to read jean.json: %v", err)
		}
		return nil
	}
	var config JeanConfig
	if err := json.Unmarshal(content, &config); err != nil {
		log.Printf("Failed to parse jean.json: %v", err)
		return nil
	}
	return &config
}

func getJeanConfig(_ context.Context, _ *core.Runtime, a gopProjectPathArgs) (*JeanConfig, error) {
	return ReadJeanConfig(a.ProjectPath), nil
}

type gopSaveJeanConfigArgs struct {
	ProjectPath string     `json:"projectPath"`
	Config      JeanConfig `json:"config"`
}

func saveJeanConfig(_ context.Context, _ *core.Runtime, a gopSaveJeanConfigArgs) (any, error) {
	encoded, err := marshalJSON(a.Config, "  ")
	if err != nil {
		return nil, fmt.Errorf("Failed to serialize config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(a.ProjectPath, "jean.json"), append(encoded, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("Failed to write jean.json: %v", err)
	}
	return nil, nil
}
