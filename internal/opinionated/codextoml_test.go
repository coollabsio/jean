package opinionated

import "testing"

func TestTOMLRemoveTableEntryKeepsOtherBytes(t *testing.T) {
	cases := []struct {
		name, in, want string
		changed        bool
	}{
		{
			name: "header table with comments and siblings",
			in: "model = \"o3\" # default\n\n# pstack plugin\n[plugins.\"pstack@pstack-claude\"]\nenabled = true # on\n\n" +
				"[plugins.\"pstack@pstack-claude\".extra]\nx = 1\n\n[plugins.\"other\"]\nenabled   =   false\n# trailing\n",
			want:    "model = \"o3\" # default\n\n[plugins.\"other\"]\nenabled   =   false\n# trailing\n",
			changed: true,
		},
		{
			name:    "key inside a [plugins] table",
			in:      "[plugins]\n\"a@b\" = { enabled = true }\n\"pstack@pstack-claude\" = { enabled = true }\n'c' = 1\n",
			want:    "[plugins]\n\"a@b\" = { enabled = true }\n'c' = 1\n",
			changed: true,
		},
		{
			name:    "dotted keys at the root",
			in:      "plugins.\"pstack@pstack-claude\".enabled = true\nplugins.keep.enabled = true\n",
			want:    "plugins.keep.enabled = true\n",
			changed: true,
		},
		{
			name: "last table without trailing newline",
			in:   "[a]\nb = 1\n\n[plugins.\"pstack@pstack-claude\"]\nenabled = true",
			want: "[a]\nb = 1\n",
		},
		{
			name: "inline plugins table is not a table",
			in:   "plugins = { \"pstack@pstack-claude\" = { enabled = true } }\n",
			want: "plugins = { \"pstack@pstack-claude\" = { enabled = true } }\n",
		},
		{
			name: "absent key",
			in:   "[plugins.\"other\"]\nenabled = true\n",
			want: "[plugins.\"other\"]\nenabled = true\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			registered, err := tomlHasTableEntry([]byte(c.in), "plugins", "pstack@pstack-claude")
			if err != nil {
				t.Fatal(err)
			}
			got, changed, err := tomlRemoveTableEntry([]byte(c.in), "plugins", "pstack@pstack-claude")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Fatalf("got\n%q\nwant\n%q", got, c.want)
			}
			if changed != (c.in != c.want) || registered != changed {
				t.Fatalf("changed = %v, registered = %v", changed, registered)
			}
		})
	}
}

func TestCodexPluginRegisteredFallsBackToTextOnInvalidTOML(t *testing.T) {
	home := t.TempDir()
	writeFile(t, codexConfigPath(home), "[plugins.\"superpowers@openai-curated\"]\nbroken = \n")
	if !codexPluginRegistered(home, "superpowers@openai-curated") {
		t.Fatal("text fallback missed the header")
	}
	var removed []string
	if err := removeCodexPluginRegistration(home, "superpowers@openai-curated", &removed); err == nil {
		t.Fatal("invalid config removed without a parse error")
	}
}
