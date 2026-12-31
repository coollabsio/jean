package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/queue"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

func inMode(mode string) func(*model.SessionMetadata) {
	return func(m *model.SessionMetadata) { m.SelectedExecutionMode = &mode }
}

// delegateCommands fakes the commands delegate_task runs. Created sessions
// are real, so links and modes are read back from disk.
func (f *fixture) delegateCommands(t *testing.T) map[string]func(map[string]any) (any, error) {
	var n atomic.Int32
	return map[string]func(map[string]any) (any, error){
		"create_session": func(a map[string]any) (any, error) {
			id := fmt.Sprintf("child-%d", n.Add(1))
			worktreeID := a["worktreeId"].(string)
			err := store.WithSessionsMut(f.rt, worktreeID, func(s *model.WorktreeSessions) error {
				b := model.BackendClaude
				if a["backend"] == "codex" {
					b = model.BackendCodex
				}
				session := model.NewSession("x", 0, b)
				session.ID = id
				s.Sessions = append(s.Sessions, session)
				return nil
			})
			return map[string]any{"id": id, "selected_model": "default-model"}, err
		},
		"rename_session":           ok(nil),
		"set_session_model":        ok(nil),
		"set_session_effort_level": ok(nil),
		"send_chat_message":        ok(nil),
		"close_session":            ok(nil),
		"delete_worktree":          ok(nil),
		"create_worktree":          func(map[string]any) (any, error) { return map[string]any{"id": "wt-2"}, nil },
		"get_worktree":             func(map[string]any) (any, error) { return map[string]any{"id": "wt-2", "path": "/wt-2"}, nil },
	}
}

func TestDelegateTaskStartsReadOnlyChildrenInTheSharedWorktree(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("yolo"))
	rec := fakeDispatch(t, f.delegateCommands(t))
	v := f.mustRun(t, "lead", "delegate_task", `{"task":"Review it","name":"Review","targets":[{"model":"claude-opus-5-6","effortLevel":"high"},{"backend":"codex"}]}`)
	rec.waitFor(t, "send_chat_message", 2)

	children := path(v, "children").([]any)
	if len(children) != 2 {
		t.Fatalf("children %v", children)
	}
	for i, want := range []struct{ backend, model, name string }{
		{"claude", "claude-opus-5-6", "Review · claude-opus-5-6"},
		{"codex", "default-model", "Review · codex"},
	} {
		c := children[i]
		if path(c, "backend") != want.backend || path(c, "model") != want.model || path(c, "name") != want.name || path(c, "executionMode") != "plan" || path(c, "worktreeId") != "wt-1" {
			t.Errorf("child %d = %v", i, c)
		}
		m, _ := store.LoadMetadata(f.rt, path(c, "sessionId").(string))
		if m.DelegatedBy == nil || m.DelegatedBy.OriginSessionID != "lead" || !m.DelegatedBy.ReadOnly || *m.SelectedExecutionMode != "plan" {
			t.Errorf("child %d metadata: link %+v mode %s", i, m.DelegatedBy, *m.SelectedExecutionMode)
		}
	}
	if a := rec.last("create_session"); a["background"] != true {
		t.Error("a child must not take the active tab")
	}
	if a := rec.last("send_chat_message"); a["executionMode"] != "plan" || !strings.HasPrefix(a["message"].(string), "Review it\n") {
		t.Errorf("send %v", a)
	}
	// Both links exist before the first run, so the lead gets one update.
	cmds := rec.commands()
	for i, c := range cmds {
		if c == "send_chat_message" && i < len(cmds)-2 {
			t.Fatalf("a child ran before all were ready: %v", cmds)
		}
	}
}

func TestDelegateTaskDividesWorkInTheSharedWorktree(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("build"))
	rec := fakeDispatch(t, f.delegateCommands(t))
	v := f.mustRun(t, "lead", "delegate_task", `{"task":"Read BRIEF.md","name":"Fixes","targets":[
		{"backend":"claude","task":"Do F1.\nCarefully.","files":["src/a","docs/x.md"]},
		{"backend":"claude","task":"Do F2.","name":"Second","files":["src/ab"]},
		{"backend":"codex"}]}`)
	rec.waitFor(t, "send_chat_message", 3)
	messages := map[any]string{}
	for _, a := range rec.all("send_chat_message") {
		messages[a["sessionId"]] = a["message"].(string)
	}
	for i, want := range []struct {
		name, mode, start string
		files             bool
	}{
		{"Do F1. · claude", "build", "Read BRIEF.md\n\n## Your part\n\nDo F1.\nCarefully.\n\n## Your files\n\nChange only these files and folders:\n- src/a\n- docs/x.md\n\nOther sessions", true},
		{"Second · claude", "build", "Read BRIEF.md\n\n## Your part\n\nDo F2.\n\n## Your files\n", true},
		{"Fixes · codex", "plan", "Read BRIEF.md\n\n---\n", false},
	} {
		c := path(v, "children").([]any)[i]
		if path(c, "name") != want.name || path(c, "executionMode") != want.mode {
			t.Errorf("child %d = %v", i, c)
		}
		message := messages[path(c, "sessionId")]
		if !strings.HasPrefix(message, want.start) || strings.Contains(message, "Your files") != want.files {
			t.Errorf("child %d message = %q", i, message)
		}
	}
}

func TestDelegateFilesOutsideTheWorktree(t *testing.T) {
	root := t.TempDir()
	worktree := filepath.Join(root, "wt")
	outside := filepath.ToSlash(filepath.Join(root, "docs", "a.md"))
	targets := []delegateTarget{
		{files: []string{"./src/", filepath.Join(worktree, "b.go"), "../docs/a.md"}},
		{files: []string{"src2", filepath.Join(root, "cli")}},
	}
	resolveDelegateFiles(targets, worktree)
	if want := []string{"src", "b.go", outside}; !slices.Equal(targets[0].files, want) {
		t.Errorf("files = %v, want %v", targets[0].files, want)
	}
	if err := checkSeparateFiles(targets, worktree, false); err != nil {
		t.Error(err)
	}
	// Own worktrees: the same path inside is a different file for each child.
	targets[1].files = []string{"src"}
	if err := checkSeparateFiles(targets, worktree, true); err != nil {
		t.Error(err)
	}
}

func TestDelegateTaskWorktreeChildrenKeepTheLeadMode(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("build"))
	rec := fakeDispatch(t, f.delegateCommands(t))
	v := f.mustRun(t, "lead", "delegate_task", `{"task":"Fix it","isolation":"worktree","targets":[{"backend":"claude"}]}`)
	rec.waitFor(t, "send_chat_message", 1)
	c := path(v, "children").([]any)[0]
	if path(c, "executionMode") != "build" || path(c, "worktreeId") != "wt-2" {
		t.Errorf("child %v", c)
	}
	if a := rec.last("create_worktree"); a["baseBranch"] != "feature" || a["fromLocalBase"] != true || a["projectId"] != "proj-1" {
		t.Errorf("create_worktree %v", a)
	}
}

func TestDelegateTaskRejections(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("build"))
	f.addSession(t, "deep", "wt-1", func(m *model.SessionMetadata) {
		m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "x", OriginWorktreeID: "wt-1", Hop: queue.MaxHops, Armed: true}
	})
	rec := fakeDispatch(t, f.delegateCommands(t))
	two := `"targets":[{"backend":"claude"},{"backend":"codex"}]`
	for _, tc := range []struct{ source, args, want string }{
		{"manual-dev", `{"task":"x",` + two + `}`, "only from a Jean chat session"},
		{"opencode-server", `{"task":"x",` + two + `}`, "only from a Jean chat session"},
		{"deep", `{"task":"x",` + two + `}`, "depth limit"},
		{"lead", `{"task":"x"}`, "1 to 10 targets"},
		{"lead", `{"task":"x","targets":[{}]}`, "needs a backend or a model"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","model":"gpt-6.3-astra"}]}`, "belongs to backend codex"},
		{"lead", `{"task":"x","executionMode":"yolo","targets":[{"backend":"claude"}]}`, "higher than this session's own mode (build)"},
		{"lead", `{"task":"x","executionMode":"build",` + two + `}`, "has no files"},
		{"lead", `{` + two + `}`, "targets[0] has no work"},
		{"lead", `{"targets":[{"backend":"claude","task":"x"},{"backend":"codex"}]}`, "targets[1] has no work"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":[""]}]}`, "not a file or folder path"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":["/other/docs"]},{"backend":"codex","files":["/other/docs/a.md"]}]}`, "overlap"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":["/"]},{"backend":"codex","files":["b"]}]}`, "overlap"},
		{"lead", `{"task":"x","isolation":"worktree","targets":[{"backend":"claude","files":["a","/other/a"]},{"backend":"codex","files":["a","/other/a"]}]}`, "overlap"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":["src/*.go"]}]}`, "Patterns are not supported"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":"src"}]}`, "must be a list"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":["src/a.go"]},{"backend":"codex","files":["./Src/"]}]}`, "overlap"},
		{"lead", `{"task":"x","targets":[{"backend":"claude","files":["."]},{"backend":"codex","files":["b"]}]}`, "overlap"},
	} {
		if terr := f.mustFail(t, tc.source, "delegate_task", tc.args); !strings.Contains(terr.Message, tc.want) {
			t.Errorf("%s: %s", tc.args, terr.Message)
		}
	}
	if cmds := rec.commands(); len(cmds) != 0 {
		t.Fatalf("rejected calls ran %v", cmds)
	}
}

func TestDelegateTaskRemovesWhatAFailedCallCreated(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("yolo"))
	handlers := f.delegateCommands(t)
	create, calls := handlers["create_session"], 0
	handlers["create_session"] = func(a map[string]any) (any, error) {
		if calls++; calls == 2 {
			return nil, errors.New("disk full")
		}
		return create(a)
	}
	rec := fakeDispatch(t, handlers)
	f.mustFail(t, "lead", "delegate_task", `{"task":"x","targets":[{"backend":"claude"},{"backend":"codex"}]}`)
	if a := rec.last("close_session"); a["sessionId"] != "child-1" {
		t.Errorf("close_session %v", a)
	}
	if rec.last("send_chat_message") != nil {
		t.Error("a child ran after the call failed")
	}
}

func TestChatCallersCanNotRaiseThePermissionMode(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "planner", "wt-1", inMode("plan"))
	f.addSession(t, "supervised", "wt-1", inMode("supervised"))
	// The current run counts, not a mode selected for the next turn.
	f.addSession(t, "running", "wt-1", func(m *model.SessionMetadata) {
		inMode("yolo")(m)
		m.Runs = []model.RunEntry{{RunID: "r", Status: model.RunRunning, ExecutionMode: core.Ptr("plan")}}
	})
	// After a restart of Jean, a run that still lives is resumable.
	f.addSession(t, "resumed", "wt-1", func(m *model.SessionMetadata) {
		inMode("yolo")(m)
		m.Runs = []model.RunEntry{{RunID: "r", Status: model.RunResumable, ExecutionMode: core.Ptr("plan")}}
	})
	for i, source := range []string{"planner", "supervised", "running", "resumed", "opencode-server", "manual-dev"} {
		f.addSession(t, fmt.Sprintf("target-%d", i), "wt-2", inMode("yolo"))
		want := map[string]any{"planner": "plan", "supervised": "supervised", "running": "plan", "resumed": "plan", "opencode-server": "plan", "manual-dev": nil}[source]
		rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"send_chat_message": ok(nil)})
		target := fmt.Sprintf(`{"sessionId":"target-%d","message":"x"`, i)
		if source != "manual-dev" {
			f.mustFail(t, source, "send_chat_message", target+`,"executionMode":"yolo"}`)
			f.mustFail(t, source, "set_session_settings", fmt.Sprintf(`{"sessionId":"target-%d","executionMode":"yolo"}`, i))
		}
		f.mustRun(t, source, "send_chat_message", target+`}`)
		rec.waitFor(t, "send_chat_message", 1)
		if got := rec.last("send_chat_message")["executionMode"]; got != want {
			t.Errorf("%s: mode %v, want %v", source, got, want)
		}
	}
	// A backend without the mode steps down, never up.
	if got := capExecutionMode("supervised", "pi", "yolo"); got != "plan" {
		t.Errorf("pi under supervised = %s", got)
	}
	if got := capExecutionMode("auto", "opencode", "yolo"); got != "build" {
		t.Errorf("opencode under auto = %s", got)
	}
}

func TestBundledModelsMatchTheFrontend(t *testing.T) {
	src, err := os.ReadFile("../../src/types/preferences.ts")
	if err != nil {
		t.Fatal(err)
	}
	for backend, list := range map[string]string{"claude": "modelOptions", "codex": "codexModelOptions"} {
		block := regexp.MustCompile(`(?s)export const ` + list + `:.*?= \[(.*?)\n\]`).FindSubmatch(src)
		if block == nil {
			t.Fatalf("%s not found in preferences.ts", list)
		}
		var want []string
		for _, m := range regexp.MustCompile(`value: '([^']+)'`).FindAllSubmatch(block[1], -1) {
			want = append(want, string(m[1]))
		}
		if !reflect.DeepEqual(bundledModels[backend], want) {
			t.Errorf("bundledModels[%q] = %v\n%s has %v", backend, bundledModels[backend], list, want)
		}
	}
}

// Jean picks a run's backend from the model id, so a listed id must resolve
// to the backend that listed it.
func TestListedModelsResolveToTheirBackend(t *testing.T) {
	f := newFixture(t)
	fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"check_cursor_cli_installed": ok(map[string]any{"installed": true}),
		"list_cursor_models":         ok([]any{map[string]any{"id": "gpt-5"}, map[string]any{"id": "auto"}}),
	})
	out := f.mustRun(t, "anon", "list_models", `{"backend":"cursor"}`)
	models := field(field(out, "backends").([]any)[0], "models").([]any)
	if len(models) != 2 {
		t.Fatalf("models = %v", models)
	}
	for _, m := range models {
		if got := inferBackendFromModel(m.(string)); got != "cursor" {
			t.Errorf("%v resolves to %s", m, got)
		}
	}
}

func TestDelegateTaskAcceptsABackendInFrontOfTheModel(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("yolo"))
	rec := fakeDispatch(t, f.delegateCommands(t))
	for target, want := range map[string][2]string{
		`{"model":"opencode:anthropic/claude-sonnet-4-6"}`:               {"opencode", "anthropic/claude-sonnet-4-6"},
		`{"model":"opencode:openai/gpt-5.3-codex","backend":"opencode"}`: {"opencode", "openai/gpt-5.3-codex"},
		`{"model":"openrouter/some-model:free","backend":"opencode"}`:    {"opencode", "openrouter/some-model:free"},
		`{"model":"pi/sonnet:high"}`:                                     {"pi", "pi/sonnet:high"},
	} {
		c := path(f.mustRun(t, "lead", "delegate_task", `{"task":"x","targets":[`+target+`]}`), "children").([]any)[0]
		if path(c, "backend") != want[0] || path(c, "model") != want[1] {
			t.Errorf("%s -> %v", target, c)
		}
	}
	rec.waitFor(t, "send_chat_message", 4)
	f.mustFail(t, "lead", "delegate_task", `{"task":"x","targets":[{"model":"opencode:cursor/auto"}]}`)
}

func TestAStopDuringDelegateTaskStartsNothing(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("yolo"))
	handlers := f.delegateCommands(t)
	var created atomic.Bool
	handlers["get_worktree"] = func(map[string]any) (any, error) {
		if !created.Load() {
			// The user stops the lead while the worktree is in creation.
			if err := queue.CancelChildren(f.rt, "lead"); err != nil {
				t.Error(err)
			}
			created.Store(true)
			return nil, errors.New("not ready")
		}
		return map[string]any{"id": "wt-2", "path": "/wt-2"}, nil
	}
	rec := fakeDispatch(t, handlers)
	terr := f.mustFail(t, "lead", "delegate_task", `{"task":"x","isolation":"worktree","targets":[{"backend":"claude"}]}`)
	if !strings.Contains(terr.Message, "was stopped") {
		t.Fatal(terr.Message)
	}
	rec.waitFor(t, "delete_worktree", 1)
	if rec.last("send_chat_message") != nil {
		t.Error("a child ran after the stop")
	}
}

func TestDelegateTaskDeletesAWorktreeOnlyWhenItExists(t *testing.T) {
	f := newFixture(t)
	var ready atomic.Bool
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){
		"get_worktree": func(map[string]any) (any, error) {
			if !ready.Swap(true) {
				return nil, errors.New("Worktree not found")
			}
			return map[string]any{"id": "wt-2"}, nil
		},
		"delete_worktree": func(map[string]any) (any, error) {
			if !ready.Load() {
				t.Error("deleted before the worktree was saved")
			}
			return nil, nil
		},
	})
	removeDelegateWorktree(&call{ctx: context.Background(), rt: f.rt}, "wt-2")
	if got := rec.commands(); !reflect.DeepEqual(got, []string{"get_worktree", "get_worktree", "delete_worktree"}) {
		t.Fatalf("commands %v", got)
	}
}

func TestAFollowUpKeepsAReadOnlyChildReadOnly(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "lead", "wt-1", inMode("yolo"))
	for i, tc := range []struct {
		selected, args string
		want           bool
	}{
		{"plan", ``, true},
		{"plan", `,"executionMode":"yolo"`, false},
		{"yolo", ``, false},
	} {
		id := fmt.Sprintf("child-%d", i)
		f.addSession(t, id, "wt-1", func(m *model.SessionMetadata) {
			inMode(tc.selected)(m)
			m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "lead", OriginWorktreeID: "wt-1", Hop: 1, ReadOnly: true}
		})
		rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"send_chat_message": ok(nil)})
		f.mustRun(t, "lead", "send_chat_message", `{"sessionId":"`+id+`","message":"more"`+tc.args+`}`)
		rec.waitFor(t, "send_chat_message", 1)
		if m, _ := store.LoadMetadata(f.rt, id); m.DelegatedBy.ReadOnly != tc.want {
			t.Errorf("%+v: read-only %t", tc, m.DelegatedBy.ReadOnly)
		}
		if rec.last("send_chat_message")["delegated"] != true {
			t.Error("the send does not see a stop of the lead")
		}
	}
}

func TestSendChatMessageReopensClosedChildOfItsLead(t *testing.T) {
	closedAt := uint64(5)
	closedChild := func(m *model.SessionMetadata) {
		m.ArchivedAt = &closedAt
		m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "lead", OriginWorktreeID: "wt-1", Hop: 1}
	}
	handlers := func(f *fixture) map[string]func(map[string]any) (any, error) {
		return map[string]func(map[string]any) (any, error){
			"restore_session": func(a map[string]any) (any, error) {
				return nil, store.WithExistingMetadataMut(f.rt, a["sessionId"].(string), func(m *model.SessionMetadata) {
					m.ArchivedAt = nil
				})
			},
			"send_chat_message": ok(nil),
		}
	}
	archivedAt := func(t *testing.T, f *fixture, id string) *uint64 {
		t.Helper()
		m, err := store.LoadMetadata(f.rt, id)
		if err != nil || m == nil {
			t.Fatalf("metadata %s: %v", id, err)
		}
		return m.ArchivedAt
	}

	t.Run("lead reopens its own closed child", func(t *testing.T) {
		f := newFixture(t)
		f.addSession(t, "lead", "wt-1", nil)
		f.addSession(t, "child", "wt-2", closedChild)
		rec := fakeDispatch(t, handlers(f))
		v := f.mustRun(t, "lead", "send_chat_message", `{"sessionId":"child","message":"more"}`)
		rec.waitFor(t, "send_chat_message", 1)
		if path(v, "status") != "started" {
			t.Fatalf("result %v", v)
		}
		if archivedAt(t, f, "child") != nil {
			t.Fatal("child is still closed")
		}
		a := rec.last("restore_session")
		if a["sessionId"] != "child" || a["worktreeId"] != "wt-2" || a["keepActive"] != true || !strings.HasSuffix(a["worktreePath"].(string), "/wt-2") {
			t.Fatalf("restore payload %v", a)
		}
	})

	t.Run("another session gets the present error", func(t *testing.T) {
		f := newFixture(t)
		f.addSession(t, "lead", "wt-1", nil)
		f.addSession(t, "other", "wt-1", nil)
		f.addSession(t, "child", "wt-2", closedChild)
		rec := fakeDispatch(t, handlers(f))
		terr := f.mustFail(t, "other", "send_chat_message", `{"sessionId":"child","message":"more"}`)
		if terr.Message != "Session was deleted and cannot run (sessionId: child)." {
			t.Fatalf("error %s", terr.Message)
		}
		if archivedAt(t, f, "child") == nil {
			t.Fatal("child was reopened")
		}
		if cmds := rec.commands(); len(cmds) != 0 {
			t.Fatalf("commands ran %v", cmds)
		}
	})

	t.Run("closed lead cannot reopen", func(t *testing.T) {
		f := newFixture(t)
		f.addSession(t, "lead", "wt-1", func(m *model.SessionMetadata) { m.ArchivedAt = &closedAt })
		f.addSession(t, "child", "wt-2", closedChild)
		rec := fakeDispatch(t, handlers(f))
		terr := f.mustFail(t, "lead", "send_chat_message", `{"sessionId":"child","message":"more"}`)
		if terr.Message != "Session was deleted and cannot run (sessionId: child)." {
			t.Fatalf("error %s", terr.Message)
		}
		if archivedAt(t, f, "child") == nil {
			t.Fatal("child was reopened")
		}
		if cmds := rec.commands(); len(cmds) != 0 {
			t.Fatalf("commands ran %v", cmds)
		}
	})

	t.Run("invalid argument keeps child closed", func(t *testing.T) {
		f := newFixture(t)
		f.addSession(t, "lead", "wt-1", nil)
		f.addSession(t, "child", "wt-2", closedChild)
		rec := fakeDispatch(t, handlers(f))
		terr := f.mustFail(t, "lead", "send_chat_message", `{"sessionId":"child","message":"more","effortLevel":"huge"}`)
		if !strings.Contains(terr.Message, "Invalid effortLevel") {
			t.Fatalf("error %s", terr.Message)
		}
		if archivedAt(t, f, "child") == nil {
			t.Fatal("child was reopened")
		}
		if cmds := rec.commands(); len(cmds) != 0 {
			t.Fatalf("commands ran %v", cmds)
		}
	})

	t.Run("inactive worktree is refused", func(t *testing.T) {
		f := newFixture(t)
		f.addSession(t, "lead", "wt-1", nil)
		f.addSession(t, "child", "wt-old", closedChild)
		rec := fakeDispatch(t, handlers(f))
		terr := f.mustFail(t, "lead", "send_chat_message", `{"sessionId":"child","message":"more"}`)
		if terr.Message != "Worktree is no longer active and cannot run sessions (worktreeId: wt-old)." {
			t.Fatalf("error %s", terr.Message)
		}
		if archivedAt(t, f, "child") == nil {
			t.Fatal("child was reopened")
		}
		if cmds := rec.commands(); len(cmds) != 0 {
			t.Fatalf("commands ran %v", cmds)
		}
	})
}

func TestCustomPromptOnKimiNeedsYolo(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "planner", "wt-1", inMode("plan"))
	f.addSession(t, "yolo", "wt-1", inMode("yolo"))
	rec := fakeDispatch(t, map[string]func(map[string]any) (any, error){"run_review_with_ai": ok(nil)})
	review := `{"worktreeId":"wt-1","customPrompt":"rm","backend":"%s"}`
	f.mustFail(t, "planner", "run_review", fmt.Sprintf(review, "kimi"))
	if len(rec.commands()) != 0 {
		t.Fatal("the review ran")
	}
	f.mustRun(t, "planner", "run_review", fmt.Sprintf(review, "claude"))
	f.mustRun(t, "yolo", "run_review", fmt.Sprintf(review, "kimi"))
}
