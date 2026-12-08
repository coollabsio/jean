package terminal

import (
	"encoding/json"
	"testing"

	"github.com/coollabsio/jean/internal/projects"
)

func worktreeBase() worktreeRef {
	return worktreeRef{id: "wt-base", name: "jean", path: "/repos/jean", projectID: "proj-1", isBase: true}
}

func worktreeFeature() worktreeRef {
	return worktreeRef{id: "wt-feat", name: "fuzzy-tiger", path: "/jean/jean/fuzzy-tiger", projectID: "proj-1"}
}

func testProjects() []projectRef { return []projectRef{{id: "proj-1", name: "jean"}} }

func live(id, path, command string) liveCommandTerminal {
	return liveCommandTerminal{terminalID: id, worktreePath: path, command: command}
}

func TestURLFromListenAddress(t *testing.T) {
	for _, c := range []struct {
		addr string
		port uint16
		want string
	}{
		{"*:5173", 5173, "http://127.0.0.1:5173"},
		{"0.0.0.0:3000", 3000, "http://127.0.0.1:3000"},
		{"[::]:8080", 8080, "http://127.0.0.1:8080"},
		{"127.0.0.1:1420", 1420, "http://127.0.0.1:1420"},
		{"[::1]:3000", 3000, "http://[::1]:3000"},
	} {
		if got := urlFromListenAddress(c.addr, c.port); got != c.want {
			t.Errorf("urlFromListenAddress(%q) = %q", c.addr, got)
		}
	}
}

func TestLiveRunTerminalReportsWorktreePortAndURL(t *testing.T) {
	result := assembleRunEnvironments(
		[]liveCommandTerminal{live("term-1", "/jean/jean/fuzzy-tiger/", "bun run dev")},
		nil,
		[]portInfo{{TerminalID: "term-1", Port: 5173, ProcessName: "bun", LocalAddress: "127.0.0.1:5173"}},
		[]worktreeRef{worktreeBase(), worktreeFeature()},
		testProjects(),
		map[string]string{"wt-feat": "sess-active"},
		nil,
		runEnvironmentFilter{},
	)
	got, _ := json.Marshal(result)
	want := `{"environments":[{"running":true,"terminalId":"term-1","worktreeId":"wt-feat","worktreeName":"fuzzy-tiger",` +
		`"worktreePath":"/jean/jean/fuzzy-tiger","isBaseSession":false,"projectId":"proj-1","projectName":"jean",` +
		`"sessionId":"sess-active","command":"bun run dev","commandArgs":null,` +
		`"ports":[{"port":5173,"processName":"bun","localAddress":"127.0.0.1:5173","url":"http://127.0.0.1:5173","source":"listening"}],` +
		`"url":"http://127.0.0.1:5173"}]}`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestBaseSessionWorktreeIsFlagged(t *testing.T) {
	result := assembleRunEnvironments(
		[]liveCommandTerminal{live("term-base", "/repos/jean", "npm start")},
		nil, nil, []worktreeRef{worktreeBase(), worktreeFeature()}, testProjects(), nil, nil, runEnvironmentFilter{},
	)
	if len(result.Environments) != 1 || !result.Environments[0].IsBaseSession || *result.Environments[0].WorktreeID != "wt-base" {
		t.Fatalf("got %+v", result.Environments)
	}
}

func TestSessionCLITerminalsAreExcluded(t *testing.T) {
	cli := live("term-cli", "/repos/jean", "/bin/claude")
	cli.sessionID = ptr("sess-1")
	persisted := persistedCommandTerminal{
		worktreeID: "wt-base", terminalID: "term-cli-persisted", command: "/bin/codex",
		sessionID: ptr("sess-2"), kind: ptr("session"),
	}
	result := assembleRunEnvironments([]liveCommandTerminal{cli}, []persistedCommandTerminal{persisted},
		nil, []worktreeRef{worktreeBase()}, testProjects(), nil, nil, runEnvironmentFilter{})
	if got, _ := json.Marshal(result); string(got) != `{"environments":[]}` {
		t.Fatalf("got %s", got)
	}
}

func TestPersistedStoppedRunTerminalIsNotRunning(t *testing.T) {
	persisted := persistedCommandTerminal{worktreeID: "wt-feat", terminalID: "term-stopped", command: "bun run dev", kind: ptr("panel")}
	configured := map[string][]projects.PortEntry{"wt-feat": {{Port: 5173, Label: "vite"}}}
	result := assembleRunEnvironments(nil, []persistedCommandTerminal{persisted}, nil,
		[]worktreeRef{worktreeFeature()}, testProjects(), nil, configured, runEnvironmentFilter{})
	env := result.Environments
	// Configured ports only count for running terminals.
	if len(env) != 1 || env[0].Running || env[0].Command != "bun run dev" || *env[0].WorktreeID != "wt-feat" || env[0].URL != nil || len(env[0].Ports) != 0 {
		t.Fatalf("got %+v", env)
	}
}

func TestFiltersByWorktreeAndProject(t *testing.T) {
	terms := []liveCommandTerminal{live("term-a", "/repos/jean", "npm start"), live("term-b", "/jean/jean/fuzzy-tiger", "bun run dev")}
	worktrees := []worktreeRef{worktreeBase(), worktreeFeature()}
	run := func(f runEnvironmentFilter) []runEnvironment {
		return assembleRunEnvironments(terms, nil, nil, worktrees, testProjects(), nil, nil, f).Environments
	}
	if got := run(runEnvironmentFilter{WorktreeID: ptr("wt-feat")}); len(got) != 1 || got[0].TerminalID != "term-b" {
		t.Fatalf("by worktree: %+v", got)
	}
	// Sorted by worktree name: fuzzy-tiger before jean.
	if got := run(runEnvironmentFilter{ProjectID: ptr("proj-1")}); len(got) != 2 || got[0].TerminalID != "term-b" {
		t.Fatalf("by project: %+v", got)
	}
	if got := run(runEnvironmentFilter{ProjectID: ptr("proj-missing")}); len(got) != 0 {
		t.Fatalf("other project: %+v", got)
	}
}

func TestConfiguredHostOverridesListenURLAndConfiguredPortsAreAdded(t *testing.T) {
	configured := map[string][]projects.PortEntry{"wt-feat": {
		{Port: 5173, Label: "vite", Host: ptr("localhost")},
		{Port: 8787, Label: "api"},
	}}
	result := assembleRunEnvironments(
		[]liveCommandTerminal{live("term-1", "/jean/jean/fuzzy-tiger", "bun run dev")},
		nil,
		[]portInfo{{TerminalID: "term-1", Port: 5173, ProcessName: "node", LocalAddress: "*:5173"}},
		[]worktreeRef{worktreeFeature()}, testProjects(), nil, configured, runEnvironmentFilter{},
	)
	env := result.Environments[0]
	if *env.URL != "http://localhost:5173" || env.Ports[0].Source != "listening" {
		t.Fatalf("got %+v", env)
	}
	if len(env.Ports) != 2 || env.Ports[1].Source != "configured" || env.Ports[1].URL != "http://127.0.0.1:8787" || env.Ports[1].ProcessName != nil {
		t.Fatalf("configured port: %+v", env.Ports)
	}
}

func TestGetRunEnvironmentsCommandReadsPersistedPanelTerminals(t *testing.T) {
	rt, _ := newRuntime(t)
	worktree := t.TempDir()
	if err := projects.SaveProjectsData(rt, &projects.ProjectsData{
		Projects:  []projects.Project{{ID: "p", Name: "proj", Path: t.TempDir(), DefaultBranch: "main"}},
		Worktrees: []projects.Worktree{{ID: "w", ProjectID: "p", Name: "wt", Path: worktree, CreatedAt: 1}},
	}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, rt.DataDir+"/ui-state.json", `{"terminal_instances":{"w":[{"id":"t1","command":" bun run dev ","command_args":["--port","1"],"label":"dev","kind":"panel","session_id":null}]}}`)

	got := mustDispatch(t, rt, "get_run_environments", map[string]any{"worktreeId": "w"})
	want := `{"environments":[{"running":false,"terminalId":"t1","worktreeId":"w","worktreeName":"wt","worktreePath":"` + worktree +
		`","isBaseSession":false,"projectId":"p","projectName":"proj","sessionId":null,"command":"bun run dev","commandArgs":["--port","1"],"ports":[],"url":null}]}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
