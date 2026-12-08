package proc

import (
	"strconv"
	"testing"
)

func TestChildDepthEnv(t *testing.T) {
	for env, want := range map[string]string{
		"":           "1",
		"0":          "1",
		"2":          "3",
		"junk":       "1",
		"-1":         "1",
		"4294967295": "4294967295", // saturates
		"4294967296": "1",          // out of u32 range parses as 0
	} {
		t.Setenv(MCPDepthEnv, env)
		key, value := ChildDepthEnv()
		if key != "JEAN_MCP_DEPTH" || value != want {
			t.Errorf("depth %q: got %s=%s, want %s", env, key, value, want)
		}
		if _, err := strconv.ParseUint(value, 10, 32); err != nil {
			t.Error(err)
		}
	}
}
