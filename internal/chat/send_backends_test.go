package chat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Per-backend wiring of send_chat_message for Devin, Antigravity and
// Command Code: the arguments, system prompt and post-turn handling each
// Rust arm in commands.rs send_chat_message_inner has.

const (
	testLinkedPath    = "/linked/repo"
	testProjectPrompt = "Project rule for every agent."
	// linkedShortText is build_kimi_system_prompt's linked-project line;
	// linkedLongText is the one of the standard arms and the terminal context.
	linkedShortText = "Check these directories for instructions and documentation:\n- " + testLinkedPath
	linkedLongText  = "(e.g., CLAUDE.md, AGENTS.md, docs/):\n- " + testLinkedPath
)

// linkProject makes wt-1 a worktree of a project with a custom prompt and
// one linked project, so the prompt shows how a backend lists linked
// projects.
func (h *sendHarness) linkProject() {
	h.t.Helper()
	prompt := testProjectPrompt
	data := &projects.ProjectsData{
		Projects: []projects.Project{
			{ID: "p1", Name: "app", Path: h.wtPath, DefaultBranch: "main", CustomSystemPrompt: &prompt, LinkedProjectIDs: []string{"p2"}},
			{ID: "p2", Name: "lib", Path: testLinkedPath, DefaultBranch: "main", Order: 1},
		},
		Worktrees: []projects.Worktree{{ID: "wt-1", ProjectID: "p1", Name: "feature", Path: h.wtPath, Branch: "feature"}},
	}
	if err := projects.SaveProjectsData(h.rt, data); err != nil {
		h.t.Fatal(err)
	}
}

func (h *sendHarness) mutate(sessionID string, f func(*model.Session)) {
	h.t.Helper()
	if err := mutateSession(h.rt, "wt-1", sessionID, f); err != nil {
		h.t.Fatal(err)
	}
}

// Rust: the Devin arm and the code around it. A cloud session runs the
// remote model, gets no MCP config and no linked projects; a local one
// keeps its own model and the MCP config. The orchestrator never cleans
// Devin's registry entries (the Devin worker owns them) and never stores
// its resume id (saved before prompting).
func TestDevinTurnUsesCloudModelLocalOnlyMCPAndKeepsItsRegistrations(t *testing.T) {
	h := newSendHarness(t)
	h.linkProject()
	session := h.createSession("devin")
	options, err := model.RawValue([]byte(`[{"id":"model","category":"model","currentValue":"remote-model"}]`))
	if err != nil {
		t.Fatal(err)
	}
	h.mutate(session.ID, func(s *model.Session) {
		s.SelectedModel = core.Ptr("devin/local-model")
		s.DevinLocation = model.DevinCloud
		s.DevinConfigOptions = options
	})

	const pid = 424242
	var requests []backend.TurnRequest
	setFakeRun(t, model.BackendDevin, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		requests = append(requests, *req)
		registry.RegisterProcess(req.SessionID, pid)
		return &backend.TurnResult{Content: "Devin finished the work.", ResumeID: "devin-remote-1", PID: pid}, nil
	})
	t.Cleanup(func() { registry.UnregisterProcess(session.ID) })

	frontendMCP := `{"mcpServers":{"other":{"command":"x"}}}`
	if _, err := h.send(session.ID, "do it in the cloud", map[string]any{"mcpConfig": frontendMCP, "executionMode": "build"}); err != nil {
		t.Fatal(err)
	}
	cloud := requests[0]
	if cloud.Model != "devin/remote-model" {
		t.Errorf("cloud model %q, want the remote model", cloud.Model)
	}
	if cloud.MCPConfig != "" {
		t.Errorf("cloud Devin must get no MCP config, got %q", cloud.MCPConfig)
	}
	if cloud.Devin.Location != model.DevinCloud {
		t.Errorf("location %v", cloud.Devin.Location)
	}
	assertContains(t, "cloud prompt", cloud.SystemPrompt, testProjectPrompt, recapInstruction)
	assertNotContains(t, "cloud prompt", cloud.SystemPrompt, testLinkedPath)
	if !registry.IsProcessRegistered(session.ID, pid) {
		t.Error("send_chat_message cleaned Devin's registry entry; Rust leaves it to the Devin worker")
	}
	if saved := h.session(session.ID); saved.DevinSessionID != nil {
		t.Errorf("Devin resume id must not be stored by the orchestrator, got %q", *saved.DevinSessionID)
	}
	if _, ok := eventNamed(h.takeEvents(), "chat:done"); !ok {
		t.Error("Devin gets chat:done from send_chat_message")
	}

	registry.UnregisterProcess(session.ID)
	h.mutate(session.ID, func(s *model.Session) { s.DevinLocation = model.DevinLocal })
	if _, err := h.send(session.ID, "now locally", map[string]any{"mcpConfig": frontendMCP}); err != nil {
		t.Fatal(err)
	}
	local := requests[1]
	if local.Model != "devin/local-model" {
		t.Errorf("local model %q, want the session's model", local.Model)
	}
	// No Jean MCP socket runs in the test, so the merge keeps the frontend's.
	if local.MCPConfig != frontendMCP {
		t.Errorf("local MCP config %q, want the frontend's", local.MCPConfig)
	}
	assertContains(t, "local prompt", local.SystemPrompt, linkedShortText)
}

// Rust: the Antigravity arm builds build_kimi_system_prompt(..., true), and
// in plan mode the synthetic ExitPlanMode call the backend returns parks the
// session on plan approval (has_blocking_tool), not plain-text plan content.
func TestAntigravityPlanTurnWaitsOnItsExitPlanModeCall(t *testing.T) {
	h := newSendHarness(t)
	h.linkProject()
	session := h.createSession("antigravity")

	var got backend.TurnRequest
	setFakeRun(t, model.BackendAntigravity, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		got = *req
		input, _ := json.Marshal(map[string]string{"plan": "1. Do it", "source": "antigravity"})
		return &backend.TurnResult{
			Content:       "1. Do it",
			ResumeID:      "agy-1",
			ToolCalls:     []model.ToolCall{{ID: "antigravity-plan-1", Name: "ExitPlanMode", Input: input}},
			ContentBlocks: []model.ContentBlock{model.ToolUseBlock("antigravity-plan-1")},
		}, nil
	})

	reply, err := h.send(session.ID, "plan the change", map[string]any{"executionMode": "plan", "aiLanguage": "French"})
	if err != nil {
		t.Fatal(err)
	}
	want := kimiSystemPrompt(h.rt, promptRequest{
		SessionID: session.ID, WorktreeID: "wt-1", Backend: model.BackendAntigravity,
		ExecutionMode: "plan", AILanguage: "French", IncludeRecap: true,
	}, true)
	if got.SystemPrompt != want {
		t.Errorf("system prompt\n got %q\nwant %q", got.SystemPrompt, want)
	}
	assertContains(t, "antigravity prompt", got.SystemPrompt, "Respond to the user in French.", testProjectPrompt, linkedShortText, recapInstruction)
	assertNotContains(t, "antigravity prompt", got.SystemPrompt, linkedLongText, "# Instructions")

	saved := h.session(session.ID)
	if !saved.WaitingForInput || deref(saved.WaitingForInputType) != "plan" || deref(saved.PendingPlanMessageID) != reply.ID {
		t.Fatalf("antigravity plan must wait for approval: %+v", saved)
	}
	if deref(saved.AntigravitySessionID) != "agy-1" {
		t.Errorf("resume id %v", debugOpt(saved.AntigravitySessionID))
	}
}

// Rust: the Command Code arm passes build_combined_terminal_context_content
// as the system context, and only the backend's waiting_for_plan decides the
// plan wait.
func TestCommandCodeGetsTheTerminalContextAndItsOwnPlanState(t *testing.T) {
	h := newSendHarness(t)
	h.linkProject()
	session := h.createSession("commandcode")

	var got backend.TurnRequest
	waiting := false
	setFakeRun(t, model.BackendCommandcode, func(_ context.Context, _ *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
		got = *req
		return &backend.TurnResult{Content: "Here is the plan text.", ResumeID: "commandcode", WaitingForPlan: waiting}, nil
	})

	if _, err := h.send(session.ID, "plan it", map[string]any{"executionMode": "plan", "includeRecap": false}); err != nil {
		t.Fatal(err)
	}
	if want := terminalContextContent(h.rt, session.ID, "wt-1", false); got.SystemPrompt != want {
		t.Errorf("system prompt\n got %q\nwant %q", got.SystemPrompt, want)
	}
	if !strings.HasPrefix(got.SystemPrompt, "# Instructions\n\n") {
		t.Errorf("terminal context starts with the instructions block:\n%s", got.SystemPrompt)
	}
	assertContains(t, "commandcode prompt", got.SystemPrompt, testProjectPrompt, linkedLongText)
	assertNotContains(t, "commandcode prompt", got.SystemPrompt, recapInstruction)
	if saved := h.session(session.ID); saved.WaitingForInput {
		t.Fatalf("plan content without waiting_for_plan must not wait: %+v", saved)
	}

	waiting = true
	reply, err := h.send(session.ID, "plan again", map[string]any{"executionMode": "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if saved := h.session(session.ID); !saved.WaitingForInput || deref(saved.PendingPlanMessageID) != reply.ID {
		t.Fatalf("waiting_for_plan must park the session: %+v", saved)
	}
}
