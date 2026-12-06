package grok

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// The in-process ACP connection runs Grok as Jean's child where there is no
// detached host (Windows). The turn dies with Jean. A connection stays up
// for follow-up turns until it idles out.

// connIdleTimeout is GROK_ACP_IDLE_TIMEOUT.
var connIdleTimeout = 5 * time.Minute

// sessionBox is the ACP session id, shared with the steer handle so
// interjections need no connection lock.
type sessionBox struct {
	mu sync.Mutex
	id string
}

func (b *sessionBox) get() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.id
}

func (b *sessionBox) set(id string) {
	b.mu.Lock()
	b.id = id
	b.mu.Unlock()
}

// lockedText collects the child's stderr.
type lockedText struct {
	mu   sync.Mutex
	text strings.Builder
}

func (t *lockedText) add(line string) {
	t.mu.Lock()
	t.text.WriteString(line + "\n")
	t.mu.Unlock()
}

func (t *lockedText) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.text.String()
}

// grokConn is one live `grok agent stdio` child. mu is held for a whole
// turn. Rust: GrokAcpConnection.
type grokConn struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	done    <-chan struct{}
	writer  *acpWriter
	reader  *bufio.Reader
	stderr  *lockedText
	client  *clientState
	session *sessionBox
	args    []string // reuse key: Grok args plus the MCP server set
	// beforeRead runs before a read that may block on Grok: the running
	// turn flushes its buffered chunks there. Set under mu.
	beforeRead func()
	pid        int
	inUse      bool
	lastUsed   time.Time
}

// kill is kill_grok_acp_connection.
func (c *grokConn) kill() {
	c.client.releaseTerminals()
	if c.cmd.Process != nil {
		_ = c.cmd.Process.Kill()
	}
	<-c.done
}

// steerHandle lets a steer write while a turn holds the connection.
type steerHandle struct {
	writer  *acpWriter
	session *sessionBox
}

var (
	connsMu sync.Mutex
	conns   = map[string]*grokConn{}

	steerMu      sync.Mutex
	steerHandles = map[string]steerHandle{}
)

func registerSteerHandle(sessionID string, handle steerHandle) {
	steerMu.Lock()
	steerHandles[sessionID] = handle
	steerMu.Unlock()
}

func unregisterSteerHandle(sessionID string) {
	steerMu.Lock()
	delete(steerHandles, sessionID)
	steerMu.Unlock()
}

func lookupSteerHandle(sessionID string) (steerHandle, bool) {
	steerMu.Lock()
	defer steerMu.Unlock()
	handle, ok := steerHandles[sessionID]
	return handle, ok
}

// connOptions is what a connection is spawned with.
type connOptions struct {
	cliPath, sessionID, worktreeID, workingDir, existingSession, mode string
	args                                                              []string
	mcpServers                                                        []any
}

// spawnConn starts Grok and opens its ACP session. The steer handle is
// published once the session is ready. Rust: spawn_grok_acp_connection.
func spawnConn(o connOptions) (*grokConn, error) {
	cmd := platform.CLICommand(o.cliPath, o.workingDir, o.args...)
	cmd.Dir = o.workingDir
	depthKey, depthValue := proc.ChildDepthEnv()
	cmd.Env = append(os.Environ(),
		"JEAN_SESSION_ID="+o.sessionID,
		agentbrowser.SessionEnv+"="+agentbrowser.SessionName(o.sessionID),
		"JEAN_WORKTREE_ID="+o.worktreeID,
		depthKey+"="+depthValue,
	)
	stderr := &lockedText{}
	stdin, stdout, done, err := startACPChild(cmd, stderr.add)
	if err != nil {
		return nil, fmt.Errorf("Failed to spawn Grok CLI: %v", err)
	}
	log.Printf("[Grok ACP] spawned pid=%d", cmd.Process.Pid)
	conn := &grokConn{
		cmd: cmd, done: done, writer: newACPWriter(stdin),
		stderr: stderr, client: newClientState(o.mode, nil), session: &sessionBox{id: o.existingSession},
		args: o.args, pid: cmd.Process.Pid, inUse: true, lastUsed: time.Now(),
	}
	conn.reader = bufio.NewReader(proc.FlushBeforeRead(stdout, func() {
		if conn.beforeRead != nil {
			conn.beforeRead()
		}
	}))
	sessionID, err := openSession(conn.reader, conn.writer, conn.client, o.workingDir, o.existingSession, o.mcpServers, false)
	if err != nil {
		conn.kill()
		return nil, err
	}
	conn.session.set(sessionID)
	registerSteerHandle(o.sessionID, steerHandle{writer: conn.writer, session: conn.session})
	return conn, nil
}

// getOrSpawnConn reuses the session's live connection when its args and MCP
// servers match, else replaces it. Rust: get_or_spawn_grok_acp_connection.
func getOrSpawnConn(o connOptions) (*grokConn, error) {
	// The MCP set is part of the key so toggling a server restarts ACP.
	effective := append(slices.Clone(o.args), "__jean_mcp__="+jsonText(nonNilServers(o.mcpServers)))
	connsMu.Lock()
	defer connsMu.Unlock()
	if existing := conns[o.sessionID]; existing != nil {
		existing.mu.Lock()
		keep := !isDone(existing.done) && slices.Equal(existing.args, effective)
		if !keep {
			existing.kill()
		}
		existing.mu.Unlock()
		if keep {
			// Re-publish in case a partial cleanup removed it.
			registerSteerHandle(o.sessionID, steerHandle{writer: existing.writer, session: existing.session})
			return existing, nil
		}
		delete(conns, o.sessionID)
		unregisterSteerHandle(o.sessionID)
	}
	conn, err := spawnConn(o)
	if err != nil {
		return nil, err
	}
	conn.args = effective
	conns[o.sessionID] = conn
	return conn, nil
}

func nonNilServers(servers []any) []any {
	if servers == nil {
		return []any{}
	}
	return servers
}

// dropConn kills a connection and forgets it.
func dropConn(sessionID string, conn *grokConn) {
	conn.kill()
	connsMu.Lock()
	if conns[sessionID] == conn {
		delete(conns, sessionID)
	}
	connsMu.Unlock()
	unregisterSteerHandle(sessionID)
}

// scheduleIdleCleanup kills the connection once it sat unused for
// connIdleTimeout. Rust: schedule_grok_acp_idle_cleanup.
func scheduleIdleCleanup(sessionID string, conn *grokConn) {
	time.AfterFunc(connIdleTimeout, func() {
		conn.mu.Lock()
		keep := conn.inUse || time.Since(conn.lastUsed) < connIdleTimeout
		conn.mu.Unlock()
		if keep {
			return
		}
		connsMu.Lock()
		current := conns[sessionID]
		if current != conn {
			connsMu.Unlock()
			return
		}
		delete(conns, sessionID)
		connsMu.Unlock()
		unregisterSteerHandle(sessionID)
		conn.mu.Lock()
		log.Printf("[Grok ACP] idle timeout reached; shutting down pid=%d", conn.pid)
		conn.kill()
		conn.mu.Unlock()
	})
}

// executeAttached runs the turn over the session's in-process connection.
// Rust: the cfg(not(unix)) half of execute_grok.
func executeAttached(rt *core.Runtime, t turn) (*grokResponse, int, error) {
	conn, err := getOrSpawnConn(connOptions{
		cliPath: t.cliPath, sessionID: t.SessionID, worktreeID: t.WorktreeID, workingDir: t.WorkingDir,
		existingSession: t.ResumeID, mode: t.ExecutionMode, args: t.args, mcpServers: t.mcpServers,
	})
	if err != nil {
		return nil, 0, err
	}
	conn.mu.Lock()
	conn.inUse = true
	pid := conn.pid
	if t.OnPID != nil {
		t.OnPID(pid)
	}
	if !registry.RegisterProcess(t.SessionID, pid) {
		conn.inUse = false
		conn.lastUsed = time.Now()
		session := conn.session.get()
		conn.mu.Unlock()
		return &grokResponse{SessionID: session, Cancelled: true}, pid, nil
	}
	isRunning := func() bool { return registry.IsProcessRegistered(t.SessionID, pid) }
	conn.client.mode = t.ExecutionMode
	conn.client.scope = acp.AttachedScope(rt, t.SessionID, t.WorktreeID, t.OutputFile, model.BackendGrok, isRunning)
	events := newGrokEvents(rt, t.SessionID, t.WorktreeID)
	conn.beforeRead = events.flushChunks
	response, err := sendPrompt(rt, conn, events, t, isRunning)
	conn.client.scope, conn.beforeRead = nil, nil
	if err != nil {
		cancelled := !isRunning()
		registry.UnregisterProcess(t.SessionID)
		conn.inUse = false
		dead := cancelled || isDone(conn.done)
		conn.mu.Unlock()
		if dead {
			dropConn(t.SessionID, conn)
		}
		if cancelled {
			return &grokResponse{SessionID: t.ResumeID, Cancelled: true}, pid, nil
		}
		message := formatGrokUserError(err.Error())
		events.error(message)
		return nil, pid, errors.New(message)
	}

	cancelled := !isRunning()
	registry.UnregisterProcess(t.SessionID)
	response.Cancelled = cancelled
	exited := isDone(conn.done)
	stderr := conn.stderr.String()
	log.Printf("[Grok ACP] turn finished session=%s pid=%d cancelled=%t exited=%t content_len=%d tool_calls=%d stderr_len=%d",
		t.SessionID, pid, cancelled, exited, len(response.Content), len(response.ToolCalls), len(stderr))
	if strings.TrimSpace(stderr) != "" {
		log.Printf("[Grok ACP] stderr: %s", strings.TrimSpace(stripANSI(stderr)))
	}
	planID := ""
	if t.ExecutionMode == "plan" {
		planID = injectSyntheticPlan(response)
	}
	if !response.Cancelled {
		emitPlanTool(events, response, planID)
		response.Content = strings.TrimSpace(response.Content)
		events.done(planID != "", response.Content)
	}
	conn.inUse = false
	conn.lastUsed = time.Now()
	conn.mu.Unlock()
	if cancelled || exited {
		dropConn(t.SessionID, conn)
	} else {
		scheduleIdleCleanup(t.SessionID, conn)
	}
	return response, pid, nil
}

// emitPlanTool streams the synthetic plan tool so the live timeline has it
// before the message is saved.
func emitPlanTool(events *grokEvents, response *grokResponse, planID string) {
	if planID == "" {
		return
	}
	for _, tool := range response.ToolCalls {
		if tool.ID == planID {
			events.toolUse(parsedToolCall{ID: tool.ID, Name: tool.Name, Input: tool.Input.Any()})
			return
		}
	}
}

// sendPrompt sends one prompt and streams Grok's updates as chat events
// until Grok answers it. Rust: send_grok_acp_prompt.
func sendPrompt(rt *core.Runtime, conn *grokConn, events *grokEvents, t turn, isRunning func() bool) (*grokResponse, error) {
	prompt, err := buildACPPrompt(t.prepared)
	if err != nil {
		return nil, err
	}
	sessionID := conn.session.get()
	promptID, err := conn.writer.request("session/prompt", map[string]any{"sessionId": sessionID, "prompt": prompt})
	if err != nil {
		return nil, err
	}
	// Steer text-only prompts queued before the connection was ready.
	backend.QueueService().TriggerQueueSteer(rt, model.BackendGrok, t.WorktreeID, t.WorkingDir, t.SessionID)

	response := &grokResponse{SessionID: sessionID}
	// The todo list accumulates across the turn so merge patches keep labels.
	var todoSnapshot []any
	textResumes := false
	upsertTool := func(tool parsedToolCall) {
		events.flushChunks()
		applyTodoWriteSnapshot(&tool, &todoSnapshot)
		upsertToolCall(&response.ToolCalls, tool)
		ensureToolUse(&response.ContentBlocks, tool.ID)
		events.toolUse(tool)
	}
	for {
		line, err := conn.reader.ReadString('\n')
		if err != nil && line == "" {
			events.flushChunks()
			if !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("Failed to read Grok ACP prompt stream: %v", err)
			}
			if !isRunning() {
				// Stopped by the user: keep what streamed as a cancelled turn.
				response.Cancelled = true
				response.Content = strings.TrimSpace(response.Content)
				return response, nil
			}
			return nil, errors.New("Grok ACP exited before prompt completed")
		}
		trimmed := strings.TrimSpace(line)
		value, ok := decodeJSON(trimmed)
		if !ok {
			continue
		}
		logDebug("[Grok ACP] %s", trimmed)
		_, hasMethod := lookup(value, "method")
		_, hasID := lookup(value, "id")
		if hasMethod && hasID {
			answerClientRequest(conn.writer, conn.client, value, "during prompt")
			continue
		}
		if id, ok := extractACPSessionID(value); ok {
			response.SessionID = id
		}
		if update, ok := extractACPUpdate(value); ok {
			kind, _ := getString(update, "sessionUpdate")
			resumed := textResumes
			textResumes = kind != "agent_message_chunk"
			switch kind {
			case "agent_message_chunk":
				if text, ok := extractTextFromACPContent(get(update, "content")); ok && text != "" {
					text = joinResumedText(response.Content, text, resumed)
					response.Content += text
					pushTextBlock(&response.ContentBlocks, text)
					events.pushChunk(text)
				}
			case "tool_call":
				if tool, ok := extractACPToolCall(update); ok {
					upsertTool(tool)
				}
			case "tool_call_update":
				if tool, ok := extractACPToolCall(update); ok {
					upsertTool(tool)
				}
				toolUseID, idOK := firstString(update, []string{"toolCallId"}, []string{"tool_call_id"})
				output, outputOK := acpToolOutput(update)
				if idOK && outputOK {
					events.flushChunks()
					setToolResult(response.ToolCalls, toolUseID, output)
					events.toolResult(toolUseID, output)
				}
			case "plan":
				if tool, ok := extractACPPlanTodoWrite(update); ok {
					upsertTool(tool)
				}
			}
		} else if blocks, ok := extractMessageBlocks(value); ok {
			events.flushChunks()
			processMessageBlocks(blocks, &response.Content, &response.ContentBlocks, &response.ToolCalls, streamCallbacks{
				OnChunk: events.chunkRaw, OnToolUse: events.toolUse, OnToolResult: events.toolResult,
			})
		}
		if id, ok := asI64(get(value, "id")); ok && id == promptID {
			if errValue, failed := lookup(value, "error"); failed {
				events.flushChunks()
				return nil, errors.New(formatGrokUserError(extractGrokErrorMessage(errValue)))
			}
			if response.Usage == nil {
				if meta, ok := lookup(value, "result", "_meta"); ok {
					response.Usage = usageFromACPMeta(meta)
				}
			}
			break
		}
	}
	events.flushChunks()
	response.Content = strings.TrimSpace(response.Content)
	conn.session.set(response.SessionID)
	return response, nil
}
