package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"testing"

	"github.com/coollabsio/jean/internal/core"
)

var update = flag.Bool("update", false, "rewrite testdata/commands.json")

// commands.json describes every command this binary links (the
// --list-commands list): its typed argument keys (null for a raw Register
// handler) and whether it is desktop-only.
// src/lib/server-command-routing.commands.test.ts reads it to check that each
// command addressing a server-owned resource has a routing owner, so vitest
// needs no Go toolchain.
const fixture = "testdata/commands.json"

func TestCommandsFixtureIsCurrent(t *testing.T) {
	got, err := json.MarshalIndent(core.CommandSpecs(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *update {
		if err := os.WriteFile(fixture, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(fixture)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("%s is stale. Refresh it: go test ./cmd/jean/ -run TestCommandsFixtureIsCurrent -update", fixture)
	}
}
