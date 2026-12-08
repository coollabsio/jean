package jeanmcp

import (
	"encoding/json"
	"os"
	"testing"
)

// goldenCase is one case of testdata/golden.json: config edits recorded
// from an earlier Jean version (its JSONC patcher and toml_edit 0.23.10), so
// Go writes the same bytes as that version did.
type goldenCase struct {
	Name      string `json:"name"`
	Op        string `json:"op"`
	Input     string `json:"input"`
	Container string `json:"container"`
	Key       string `json:"key"`
	Clear     bool   `json:"clear"`
	Command   string `json:"command"`
	Backend   string `json:"backend"`
	Headers   bool   `json:"headers"`
	Want      string `json:"want"`
}

func TestOutputMatchesGoldenByteForByte(t *testing.T) {
	data, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	patchValue := map[string]any{
		"type":    "stdio",
		"command": "/c",
		"args":    []any{"--jean-mcp-stdio"},
		"env":     map[string]any{"A": "1", "B": "<&>"},
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var got string
			var err error
			switch c.Op {
			case "patch":
				got, err = patchJSONCObjectProperty(c.Input, c.Container, c.Key, patchValue)
			case "remove":
				var found bool
				got, found, err = removeJSONCObjectProperty(c.Input, c.Container, c.Key)
				if !found {
					t.Fatal("property not found")
				}
			case "toml-install":
				entry := Entry{Mode: ModeProd, ServerName: "jean", Command: c.Command, Socket: "/tmp/jean.sock", Token: "tok"}
				block, value := entry.codexTable()
				got, err = setTOMLTable(c.Input, "mcp_servers", "jean", block, value, c.Clear)
			case "toml-remote":
				var headers map[string]string
				if c.Headers {
					headers = map[string]string{"Authorization": "Bearer t"}
				}
				got, err = installRemoteTOML(c.Input, "mcp_servers", c.Backend, "orbit", "https://orbit.test/mcp", headers)
			case "toml-remove":
				var found bool
				got, found, err = removeTOMLTable(c.Input, "mcp_servers", "orbit")
				if !found {
					t.Fatal("table not found")
				}
			default:
				t.Fatalf("unknown op %q", c.Op)
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != c.Want {
				t.Errorf("output differs from golden\n--- got\n%s\n--- want\n%s", got, c.Want)
			}
		})
	}
}
