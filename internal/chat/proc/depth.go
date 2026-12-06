package proc

import (
	"math"
	"os"
	"strconv"
	"strings"
)

// MCPDepthEnv carries the Jean MCP recursion depth to spawned agents
// (Rust JEAN_MCP_DEPTH_ENV).
const MCPDepthEnv = "JEAN_MCP_DEPTH"

// ChildDepthEnv returns the env pair to set on a spawned child process so it
// knows its Jean MCP recursion depth: this process's depth plus one.
func ChildDepthEnv() (key, value string) {
	depth, err := strconv.ParseUint(strings.TrimPrefix(os.Getenv(MCPDepthEnv), "+"), 10, 32)
	if err != nil {
		depth = 0
	}
	if depth < math.MaxUint32 {
		depth++
	}
	return MCPDepthEnv, strconv.FormatUint(depth, 10)
}
