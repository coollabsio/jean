package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/server"
	clicodex "github.com/coollabsio/jean/internal/cli/codex"
	"github.com/coollabsio/jean/internal/core"
)

// The test binary doubles as the Codex CLI when JEAN_FAKE_CODEX=1:
// `codex exec ...` prints a structured answer, and `codex app-server
// --listen stdio://` plays a scripted app-server (see fakeAppServer).
func TestMain(m *testing.M) {
	if os.Getenv("JEAN_FAKE_CODEX") == "1" {
		if len(os.Args) > 1 && os.Args[1] == "exec" {
			os.Exit(fakeExec(os.Args[1:]))
		}
		os.Exit(fakeAppServer())
	}
	os.Exit(m.Run())
}

// fakeExec checks the schema file and answers with the prompt it read.
func fakeExec(args []string) int {
	prompt, _ := io.ReadAll(os.Stdin)
	schema := ""
	for i, a := range args {
		if a == "--output-schema" && i+1 < len(args) {
			data, _ := os.ReadFile(args[i+1])
			schema = string(data)
		}
	}
	if strings.Contains(string(prompt), "fail") {
		fmt.Println(`{"type":"turn.failed","error":{"message":"Model is not available"}}`)
		return 1
	}
	answer := jv.Marshal(map[string]any{"prompt": string(prompt), "schema": schema, "args": strings.Join(args, " ")})
	fmt.Println(`{"type":"thread.started","thread_id":"t"}`)
	fmt.Println(jv.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"type": "agent_message", "text": answer}}))
	return 0
}

// fakeAppServer answers Jean's requests. turn/start replies, then streams a
// turn whose shape depends on the prompt text:
//   - "plan": a plan item and a final answer
//   - "fail": a failed turn
//   - "ask": a command only the user can approve
//   - anything else: an embedded-CLI command Jean approves itself
//
// Once Jean answers the approval, the turn ends with an agent message
// "decision=<decision>" and usage.
func fakeAppServer() int {
	out := bufio.NewWriter(os.Stdout)
	var mu sync.Mutex
	send := func(v any) {
		mu.Lock()
		defer mu.Unlock()
		out.WriteString(jv.Marshal(v) + "\n")
		out.Flush()
	}
	notify := func(method string, params string) {
		p, _ := jv.DecodeString(params)
		send(map[string]any{"jsonrpc": "2.0", "method": method, "params": p})
	}
	reply := func(id any, result string) {
		r, _ := jv.DecodeString(result)
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": r})
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return 0
		}
		msg, ok := jv.DecodeString(line)
		if !ok {
			continue
		}
		id := jv.Get(msg, "id")
		method := jv.StrOr(msg, "method", "")
		params := jv.Get(msg, "params")
		switch method {
		case "":
			// Jean's answer to the approval request.
			decision := jv.StrOr(jv.Get(msg, "result"), "decision", "?")
			notify("item/completed", `{"item":{"id":"cmd-1","type":"commandExecution","command":"x","aggregatedOutput":"ok"}}`)
			notify("item/agentMessage/delta", jv.Marshal(map[string]any{"delta": "decision=" + decision}))
			notify("item/completed", jv.Marshal(map[string]any{"item": map[string]any{"id": "msg-1", "type": "agentMessage", "text": "decision=" + decision}}))
			notify("thread/tokenUsage/updated", `{"tokenUsage":{"inputTokens":10,"outputTokens":5,"cachedInputTokens":2}}`)
			notify("turn/completed", `{"turn":{"id":"turn-1","status":"completed"}}`)
		case "initialize":
			reply(id, `{"userAgent":"fake"}`)
		case "thread/start":
			reply(id, `{"thread":{"id":"thr-new"}}`)
		case "thread/resume":
			if jv.StrOr(params, "threadId", "") == "thr-gone" {
				send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -1, "message": "thread not found"}})
				continue
			}
			reply(id, `{"thread":{"status":{"type":"idle"},"turns":[{"id":"turn-1","status":"completed","items":[{"id":"item-1","type":"userMessage","text":"q"},{"id":"item-2","type":"agentMessage","text":"recovered answer"}]}]}}`)
		case "thread/goal/get":
			reply(id, `{"goal":{"objective":"from server"}}`)
		case "skills/list":
			reply(id, jv.Marshal(map[string]any{"data": []any{map[string]any{"cwd": jv.Index(jv.Get(params, "cwds"), 0), "skills": []any{map[string]any{"name": "review", "path": "/s/review/SKILL.md", "enabled": true}}}}}))
		case "turn/start":
			reply(id, `{"turn":{"id":"turn-1"}}`)
			prompt := jv.StrOr(jv.Index(jv.Get(params, "input"), 0), "text", "")
			notify("turn/started", `{"turn":{"id":"turn-1"}}`)
			switch prompt {
			case "plan":
				notify("item/completed", `{"turnId":"turn-1","item":{"id":"plan-1","type":"plan","text":"1. Do it"}}`)
				notify("item/completed", `{"turnId":"turn-1","item":{"id":"msg-1","type":"agentMessage","phase":"final_answer","text":"Plan ready"}}`)
				notify("turn/completed", `{"turn":{"id":"turn-1","status":"completed"}}`)
			case "fail":
				notify("item/agentMessage/delta", `{"delta":"partial"}`)
				notify("turn/completed", `{"turn":{"id":"turn-1","status":"failed","error":{"message":"refresh_token_invalidated"}}}`)
			default:
				// "ask" needs the user; anything else is an embedded CLI.
				command := "claude-cli/claude --version"
				if prompt == "ask" {
					command = "rm -rf build"
				}
				notify("item/started", jv.Marshal(map[string]any{"item": map[string]any{"id": "cmd-1", "type": "commandExecution", "command": command}}))
				send(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "item/commandExecution/requestApproval",
					"params": map[string]any{"itemId": "cmd-1", "threadId": "thr-new", "turnId": "turn-1", "command": command,
						"availableDecisions": []any{"accept", "cancel"}}})
			}
		default:
			reply(id, `{}`)
		}
	}
}

// recorder collects emitted events.
type recorder struct {
	mu     sync.Mutex
	events [][2]string
}

func (r *recorder) find(name string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		if e[0] == name {
			out = append(out, e[1])
		}
	}
	return out
}

func testRuntime(t *testing.T) *core.Runtime {
	rt, _ := fakeCodex(t)
	return rt
}

// fakeCodex makes a runtime whose managed Codex CLI is this test binary,
// on the stdio transport, and records its events.
func fakeCodex(t *testing.T) (*core.Runtime, *recorder) {
	t.Helper()
	dir, err := os.MkdirTemp("", "jcx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	rt, err := core.NewRuntime(filepath.Join(dir, "d"), dir)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := clicodex.BinaryPath(rt)
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, bin); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JEAN_FAKE_CODEX", "1")
	t.Setenv("JEAN_CODEX_STDIO", "1")
	t.Setenv("HOME", dir)
	t.Cleanup(server.ShutdownServer)
	rec := &recorder{}
	t.Cleanup(rt.Subscribe(func(name string, payload json.RawMessage) {
		rec.mu.Lock()
		rec.events = append(rec.events, [2]string{name, string(payload)})
		rec.mu.Unlock()
	}))
	return rt, rec
}

func clicodexBinary(rt *core.Runtime) string { return clicodex.BinaryPath(rt) }

// ensureRunningForTest starts the fake app-server and releases the usage.
func ensureRunningForTest(rt *core.Runtime) error {
	if err := server.EnsureRunning(rt); err != nil {
		return err
	}
	server.DecrementUsageCount()
	return nil
}
