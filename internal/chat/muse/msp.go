package muse

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/store"
	cli "github.com/coollabsio/jean/internal/cli/muse"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// The Muse Session Protocol (MSP) client. Jean drives `muse serve`: JSON-RPC
// 2.0, one message per line on stdio. Messages are read into untyped JSON
// (objects as map[string]any, numbers as json.Number) and read with the
// lenient accessors below, as Rust reads serde_json::Value: a field of the
// wrong type reads as missing instead of failing the line.

const clientName = "jean"

// decodeLine parses one JSON value; ok is false for anything else
// (serde_json::from_str::<Value>).
func decodeLine(line string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

// get is Value::get: the field of an object, present even when null.
func get(v any, key string) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	field, ok := m[key]
	return field, ok
}

// getStr is get(key).and_then(Value::as_str).
func getStr(v any, key string) (string, bool) {
	field, _ := get(v, key)
	s, ok := field.(string)
	return s, ok
}

// pointer is Value::pointer over object keys.
func pointer(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		var ok bool
		if v, ok = get(v, key); !ok {
			return nil, false
		}
	}
	return v, true
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

// asU64 is Value::as_u64: non-negative integers only.
func asU64(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

// asI64 is Value::as_i64.
func asI64(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n), 10, 64)
	return i, err == nil
}

// compact is Value::to_string: compact JSON with sorted keys.
func compact(v any) string {
	value, err := model.NewValue(v)
	if err != nil {
		return "null"
	}
	return string(value)
}

func errorMessage(err any) string {
	if message, ok := getStr(err, "message"); ok {
		return message
	}
	return compact(err)
}

// commandID mints an MSP commandId: a UUIDv7 (48-bit millisecond timestamp,
// then random bits).
func commandID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	var millis [8]byte
	binary.BigEndian.PutUint64(millis[:], uint64(time.Now().UnixMilli()))
	copy(b[:6], millis[2:])
	b[6] = 0x70 | b[6]&0x0f
	b[8] = 0x80 | b[8]&0x3f
	return formatUUID(b)
}

func formatUUID(b [16]byte) string {
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// lineWriter serializes whole JSON lines onto the server's stdin; the host's
// socket goroutine writes turn/cancel while the main loop reads.
type lineWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (w *lineWriter) writeValue(v any) error {
	data, err := model.MarshalCompact(v)
	if err != nil {
		return fmt.Errorf("Failed to write to Muse: %v", err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("Failed to write to Muse: %v", err)
	}
	return nil
}

func (w *lineWriter) writeRequest(id int64, method string, params any) error {
	return w.writeValue(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

// lineSink receives every server line the client reads that is not the
// response it waits for.
type lineSink func(v any) error

func ignoreLines(any) error { return nil }

// mspClient is a minimal MSP client over a `muse serve` child's stdio.
type mspClient struct {
	stdin  *lineWriter
	reader *bufio.Reader
	nextID int64
	mode   cli.Mode
}

func newMSPClient(stdin io.Writer, stdout io.Reader, mode cli.Mode) *mspClient {
	return &mspClient{stdin: &lineWriter{w: stdin}, reader: bufio.NewReader(stdout), nextID: 1, mode: mode}
}

func (c *mspClient) notify(method string, params any) error {
	return c.stdin.writeValue(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// readValue returns the next parsed line; ok is false at EOF. Unparsable
// lines are skipped.
func (c *mspClient) readValue() (v any, ok bool, err error) {
	for {
		line, readErr := c.reader.ReadString('\n')
		if line != "" {
			if v, ok := decodeLine(strings.TrimSpace(line)); ok {
				return v, true, nil
			}
		}
		if readErr == io.EOF {
			return nil, false, nil
		}
		if readErr != nil {
			return nil, false, fmt.Errorf("Failed to read from Muse: %v", readErr)
		}
	}
}

// request sends a request and pumps lines until its response. Every other
// line is answered (server requests) and handed to sink.
func (c *mspClient) request(method string, params map[string]any, sink lineSink) (any, error) {
	id := c.nextID
	c.nextID++
	if err := c.stdin.writeRequest(id, method, params); err != nil {
		return nil, err
	}
	for {
		v, ok, err := c.readValue()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("Muse exited before responding to %s", method)
		}
		_, hasMethod := get(v, "method")
		rawID, _ := get(v, "id")
		if gotID, isInt := asI64(rawID); !hasMethod && isInt && gotID == id {
			if rpcErr, failed := get(v, "error"); failed {
				return nil, fmt.Errorf("Muse %s failed: %s", method, errorMessage(rpcErr))
			}
			return v, nil
		}
		if err := c.handleLine(v, sink); err != nil {
			return nil, err
		}
	}
}

// command sends an SS3 command: a request carrying a fresh commandId.
func (c *mspClient) command(method string, params map[string]any, sink lineSink) (any, error) {
	params["commandId"] = commandID()
	return c.request(method, params, sink)
}

// readUntil pumps lines until done matches one; ok is false at EOF.
func (c *mspClient) readUntil(done func(any) bool, sink lineSink) (v any, ok bool, err error) {
	for {
		v, ok, err := c.readValue()
		if err != nil || !ok {
			return nil, false, err
		}
		if err := c.handleLine(v, sink); err != nil {
			return nil, false, err
		}
		if done(v) {
			return v, true, nil
		}
	}
}

func (c *mspClient) handleLine(v any, sink lineSink) error {
	if err := sink(v); err != nil {
		return err
	}
	return c.answerServerRequest(v)
}

// answerServerRequest acknowledges approval/request and answers it with an
// approval/decide the execution mode picks; userInput/request is refused.
func (c *mspClient) answerServerRequest(v any) error {
	id, hasID := get(v, "id")
	method, hasMethod := getStr(v, "method")
	if !hasID || !hasMethod {
		return nil
	}
	params, _ := get(v, "params")
	switch method {
	case "approval/request":
		if err := c.stdin.writeValue(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}}); err != nil {
			return err
		}
		decision := approvalDecision(params, c.mode.AutoApprove)
		if decision == nil {
			return nil
		}
		decideID := c.nextID
		c.nextID++
		return c.stdin.writeRequest(decideID, "approval/decide", decision)
	case "userInput/request":
		return c.stdin.writeValue(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error":   map[string]any{"code": -32601, "message": "Jean does not present Muse user-input prompts"},
		})
	}
	return nil
}

// approvalDecision builds approval/decide params for an approval/request: the
// first choice whose decision is the mode's ("approved" or "denied"), else
// the first that starts with it. nil when no choice fits or a field is
// missing.
func approvalDecision(params any, autoApprove bool) map[string]any {
	wanted := "denied"
	if autoApprove {
		wanted = "approved"
	}
	rawChoices, _ := get(params, "availableChoices")
	choices, ok := rawChoices.([]any)
	if !ok {
		return nil
	}
	choice := findChoice(choices, func(d string) bool { return d == wanted })
	if choice == nil {
		choice = findChoice(choices, func(d string) bool { return strings.HasPrefix(d, wanted) })
	}
	if choice == nil {
		return nil
	}
	decision := map[string]any{"commandId": commandID()}
	for _, f := range []struct {
		from any
		key  string
		to   string
	}{
		{params, "sessionId", "sessionId"},
		{params, "approvalId", "approvalId"},
		{choice, "choiceId", "choiceId"},
		{params, "currentRequirementId", "requirementId"},
	} {
		value, ok := get(f.from, f.key)
		if !ok {
			return nil
		}
		decision[f.to] = value
	}
	return decision
}

func findChoice(choices []any, match func(string) bool) any {
	for _, choice := range choices {
		if decision, ok := getStr(choice, "decision"); ok && match(decision) {
			return choice
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Session setup shared by the host, the attached fallback, and model listing
// ---------------------------------------------------------------------------

type serveOptions struct {
	cwd             string
	mode            cli.Mode
	model           string
	developerPrompt string
	provider        string
	// extraArgs are the user's flags, already filtered by serveExtraArgs.
	extraArgs []string
}

// serveJeanArgs are the `muse serve` flags Jean passes; the user's extra
// args are filtered against them.
var serveJeanArgs = []string{
	"serve", "--trust-workspace", "--disable-request-user-input",
	"--provider", "--model", "--disable-sandbox",
}

// jsonString is serde_json's encoding of a string value.
func jsonString(s string) string {
	data, _ := model.MarshalCompact(s)
	return string(data)
}

// serveArgs is the `muse serve` argv the mode table prescribes.
func serveArgs(options serveOptions) []string {
	args := []string{"serve", "--trust-workspace", "--disable-request-user-input"}
	if options.provider != "" {
		args = append(args, "--provider", options.provider)
	}
	if m := cli.Model(options.model); m != "" {
		args = append(args, "--model", m)
	}
	if options.mode.DisableSandbox {
		args = append(args, "--disable-sandbox")
	}
	if prompt := strings.TrimSpace(options.developerPrompt); prompt != "" {
		args = append(args, "-c", "run.developer_prompt="+jsonString(prompt))
	}
	return append(args, options.extraArgs...)
}

// spawnServe starts `muse serve` and wraps its stdio in a client. env holds
// extra "KEY=VALUE" entries. stderr is relayed to Jean's stderr (the host's
// log file).
func spawnServe(cliPath string, options serveOptions, env []string) (*exec.Cmd, *mspClient, error) {
	cmd := platform.CLICommand(cliPath, options.cwd, serveArgs(options)...)
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	depthKey, depthValue := proc.ChildDepthEnv()
	cmd.Env = append(append(cmd.Env, env...), depthKey+"="+depthValue)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("Failed to open Muse stdin")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("Failed to capture Muse stdout")
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, fmt.Errorf("Failed to start Muse Code serve: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("Failed to start Muse Code serve: %v", err)
	}
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			fmt.Fprintf(os.Stderr, "[muse-serve] %s\n", scanner.Text())
		}
	}()
	return cmd, newMSPClient(stdin, stdout, options.mode), nil
}

// initialize runs `initialize` + `initialized`, requesting the session MCP
// capability.
func initialize(c *mspClient, sink lineSink) (any, error) {
	result, err := c.request("initialize", map[string]any{
		"clientInfo":   map[string]any{"name": clientName, "version": preferences.GetServerCapabilities().AppVersion},
		"capabilities": map[string]any{"requestedCapabilities": []string{"sessionMcp"}},
	}, sink)
	if err != nil {
		return nil, err
	}
	if err := c.notify("initialized", map[string]any{}); err != nil {
		return nil, err
	}
	return result, nil
}

// mspMCPServers converts a Claude-shaped `{"name": {"command","args","env"}}`
// MCP entry into MSP config.mcpServers. Each server is optional so a dead one
// never blocks a turn. nil when no entry has a command.
func mspMCPServers(entry json.RawMessage) map[string]any {
	parsed, ok := decodeLine(string(bytes.TrimSpace(entry)))
	if !ok {
		return nil
	}
	servers, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	converted := map[string]any{}
	for name, config := range servers {
		command, ok := getStr(config, "command")
		if !ok {
			continue
		}
		args, ok := get(config, "args")
		if !ok {
			args = []any{}
		}
		env, ok := get(config, "env")
		if !ok {
			env = map[string]any{}
		}
		converted[name] = map[string]any{
			"transport": "stdio", "command": command, "args": args, "env": env, "mode": "optional",
		}
	}
	if len(converted) == 0 {
		return nil
	}
	return converted
}

// openSession sends session/start, or session/resume for an existing
// session, and returns the Muse session id.
func openSession(c *mspClient, cwd string, mode cli.Mode, existingSession string, mcpServers map[string]any, sink lineSink) (string, error) {
	params := map[string]any{"permissionProfile": mode.PermissionProfile}
	if mcpServers != nil {
		params["config"] = map[string]any{"mcpServers": mcpServers}
	}
	method := "session/start"
	if existingSession != "" {
		params["sessionId"] = existingSession
		params["excludeItems"] = true
		method = "session/resume"
	} else {
		params["workspaceRoot"] = cwd
		if mode.ApprovalMode != "" {
			params["approvalMode"] = mode.ApprovalMode
		}
	}
	response, err := c.command(method, params, sink)
	if err != nil {
		return "", err
	}
	if raw, ok := pointer(response, "result", "session", "sessionId"); ok {
		if id, ok := raw.(string); ok {
			return id, nil
		}
	}
	if existingSession != "" {
		return existingSession, nil
	}
	return "", fmt.Errorf("Muse did not return a session id")
}

// turnInput is the turn/start input: the message text without its image
// markers, then each attached image inline.
func turnInput(message string) ([]any, error) {
	paths := store.ExtractImagePaths(message)
	cleaned := message
	images := make([]any, 0, len(paths))
	for _, path := range paths {
		cleaned = strings.ReplaceAll(cleaned, fmt.Sprintf("[Image attached: %s - Use the Read tool to view this image]", path), "")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("Failed to read Muse image attachment %s: %v", path, err)
		}
		images = append(images, map[string]any{
			"type":       "image",
			"base64Data": base64.StdEncoding.EncodeToString(data),
			"mediaType":  imageMediaType(path),
		})
	}
	return append([]any{map[string]any{"type": "text", "text": strings.TrimSpace(cleaned)}}, images...), nil
}

func imageMediaType(path string) string {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
	case "jpg", "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	}
	return "image/png"
}

// startTurn sends turn/start and returns the turn id ("" when none).
func startTurn(c *mspClient, sessionID, message, effort string, sink lineSink) (string, error) {
	input, err := turnInput(message)
	if err != nil {
		return "", err
	}
	params := map[string]any{"sessionId": sessionID, "input": input}
	if e := cli.ReasoningEffort(effort); e != "" {
		params["reasoningEffort"] = e
	}
	response, err := c.command("turn/start", params, sink)
	if err != nil {
		return "", err
	}
	raw, _ := pointer(response, "result", "turnId")
	turnID, _ := raw.(string)
	return turnID, nil
}

type outcomeKind int

const (
	turnCompleted outcomeKind = iota
	turnCancelled
	turnFailed
)

// turnOutcome is how a turn ended; message is set for turnFailed.
type turnOutcome struct {
	kind    outcomeKind
	message string
}

// parseTurnOutcome reads a turn/completed notification; ok is false for any
// other line.
func parseTurnOutcome(v any) (turnOutcome, bool) {
	if method, _ := getStr(v, "method"); method != "turn/completed" {
		return turnOutcome{}, false
	}
	params, ok := get(v, "params")
	if !ok {
		return turnOutcome{}, false
	}
	terminal, _ := getStr(params, "terminal")
	switch terminal {
	case "cancelled":
		return turnOutcome{kind: turnCancelled}, true
	case "failed":
		message := "Muse turn failed"
		if rpcErr, ok := get(params, "error"); ok {
			message = errorMessage(rpcErr)
		} else if reason, ok := getStr(params, "reason"); ok {
			message = reason
		}
		return turnOutcome{kind: turnFailed, message: message}, true
	}
	return turnOutcome{kind: turnCompleted}, true
}

func isTurnCompleted(v any) bool {
	_, ok := parseTurnOutcome(v)
	return ok
}
