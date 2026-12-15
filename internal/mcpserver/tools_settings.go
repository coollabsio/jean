package mcpserver

import (
	"math"
	"strings"

	"github.com/coollabsio/jean/internal/preferences"
)

// subagentLimit is one backend's max-subagents preference.
type subagentLimit struct {
	key      string // preference key
	max      int64  // highest value the CLI accepts
	nullable bool   // null means the CLI's own default
}

// subagentLimits are the backends whose concurrent-subagent cap Jean sets.
var subagentLimits = map[string]subagentLimit{
	"codex":   {key: "codex_max_agent_threads", max: math.MaxUint32},
	"claude":  {key: "claude_max_concurrent_subagents", max: math.MaxUint32, nullable: true},
	"copilot": {key: "copilot_max_concurrent_subagents", max: 256, nullable: true},
}

func init() {
	registerTools(map[string]toolFunc{
		"get_subagent_limits": func(c *call) (any, error) {
			return currentSubagentLimits(c)
		},
		"set_subagent_limit": func(c *call) (any, error) {
			backend := asciiLower(strings.TrimSpace(c.args.optionalStr("backend")))
			limit, ok := subagentLimits[backend]
			if !ok {
				return nil, invalidParams("backend must be one of claude, codex, copilot (got '%s')", backend)
			}
			var value any
			if raw, present := c.args["maxSubagents"]; !present || raw != nil {
				n, ok := c.args.i64("maxSubagents")
				if !ok || n < 1 || n > limit.max {
					return nil, invalidParams("maxSubagents for %s must be a whole number from 1 to %d", backend, limit.max)
				}
				value = n
			} else if !limit.nullable {
				return nil, invalidParams("maxSubagents for %s cannot be null", backend)
			}
			patch := map[string]any{limit.key: value}
			if _, err := dispatch(c.ctx, c.rt, "patch_preferences", map[string]any{"patch": patch}); err != nil {
				return nil, err
			}
			return currentSubagentLimits(c)
		},
	})
}

// currentSubagentLimits is each backend's saved limit; null means the CLI's
// own default.
func currentSubagentLimits(c *call) (any, error) {
	prefs, err := preferences.Load(c.rt)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"codex":   prefs.CodexMaxAgentThreads,
		"claude":  prefs.ClaudeMaxConcurrentSubagents,
		"copilot": prefs.CopilotMaxConcurrentSubagents,
	}, nil
}
