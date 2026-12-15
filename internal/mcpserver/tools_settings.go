package mcpserver

import (
	"math"

	"github.com/coollabsio/jean/internal/preferences"
)

// maxCodexAgentThreads is the uint32 bound of codex_max_agent_threads;
// Codex itself has no upper limit.
const maxCodexAgentThreads = math.MaxUint32

func init() {
	registerTools(map[string]toolFunc{
		"get_codex_settings": func(c *call) (any, error) {
			return codexSettings(c)
		},
		"set_codex_settings": func(c *call) (any, error) {
			threads, ok := c.args.i64("maxAgentThreads")
			if !ok || threads < 1 || threads > maxCodexAgentThreads {
				return nil, invalidParams("maxAgentThreads must be a whole number of at least 1")
			}
			patch := map[string]any{"codex_max_agent_threads": threads}
			if _, err := dispatch(c.ctx, c.rt, "patch_preferences", map[string]any{"patch": patch}); err != nil {
				return nil, err
			}
			return codexSettings(c)
		},
	})
}

// codexSettings is the global Codex preferences that the MCP tools expose.
func codexSettings(c *call) (any, error) {
	prefs, err := preferences.Load(c.rt)
	if err != nil {
		return nil, err
	}
	return map[string]any{"maxAgentThreads": prefs.CodexMaxAgentThreads}, nil
}
