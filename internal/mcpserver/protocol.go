package mcpserver

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/coollabsio/jean/internal/preferences"
)

// Protocol constants.
const (
	MCPProtocolVersion = "2024-11-05"
	// StdioArg launches Jean as the stdio MCP helper that coding agents run.
	StdioArg = "--jean-mcp-stdio"
	// SocketEnv, TokenEnv, SessionEnv and DepthEnv tell the helper which Jean
	// socket to call, its token, the calling session and the delegation depth.
	SocketEnv  = "JEAN_MCP_SOCKET"
	TokenEnv   = "JEAN_MCP_TOKEN"
	SessionEnv = "JEAN_MCP_SESSION"
	DepthEnv   = "JEAN_MCP_DEPTH"
	// ClaudePermissionPromptTool is the tool Claude CLI calls through
	// --permission-prompt-tool (Supervised, and YOLO with Chrome).
	ClaudePermissionPromptTool = "claude_permission_prompt"
)

// JSON-RPC error codes the tools use.
const (
	codeInvalidParams = -32602
	codeInternal      = -32000
)

// toolError is a tool failure with its JSON-RPC code.
type toolError struct {
	Code    int
	Message string
}

func (e *toolError) Error() string { return e.Message }

func invalidParams(format string, a ...any) *toolError {
	return &toolError{Code: codeInvalidParams, Message: fmt.Sprintf(format, a...)}
}

func internalErr(format string, a ...any) *toolError {
	return &toolError{Code: codeInternal, Message: fmt.Sprintf(format, a...)}
}

// asToolError maps any error to a toolError. Plain errors are internal
// errors.
func asToolError(err error) *toolError {
	var te *toolError
	if errors.As(err, &te) {
		return te
	}
	return &toolError{Code: codeInternal, Message: err.Error()}
}

// CurrentDepth is the delegation depth of this process (JEAN_MCP_DEPTH, 0
// when unset). NextDepth is the depth to give a child.
func CurrentDepth() uint32 {
	v, err := strconv.ParseUint(os.Getenv(DepthEnv), 10, 32)
	if err != nil {
		return 0
	}
	return uint32(v)
}

func NextDepth() uint32 {
	d := CurrentDepth()
	if d == ^uint32(0) {
		return d
	}
	return d + 1
}

//go:embed tools.json
var toolsJSON []byte

// toolRegistry is every tool Jean advertises, decoded fresh on each call so
// callers can not share mutable state.
func toolRegistry() []any {
	var tools []any
	if err := decodeJSON(toolsJSON, &tools); err != nil {
		panic("mcpserver: invalid tools.json: " + err.Error())
	}
	return tools
}

func initializeResult() map[string]any {
	return map[string]any{
		"protocolVersion": MCPProtocolVersion,
		"capabilities":    map[string]any{"tools": map[string]any{}},
		"serverInfo": map[string]any{
			"name":    "jean",
			"version": preferences.GetServerCapabilities().AppVersion,
		},
		// Clients that load tool descriptions on demand still see this.
		"instructions": "To start two or more Jean sessions with work, use one delegate_task call: all children start at the same time, each target can have its own task, and you get one message with all results. When the user writes @ followed by a model id (for example @claude-opus-5-6), they want that model to do the work: call delegate_task with one target per mentioned model. Copy the text after @ to the target's model field unchanged, also when it has a backend in front (@opencode:anthropic/claude-sonnet-4-6).",
	}
}

// toolCallRequest is the name and arguments of a tools/call.
type toolCallRequest struct {
	Name      string
	Arguments json.RawMessage
	// openCodeSession is the calling session on OpenCode 2.x, "" for others.
	openCodeSession string
}

// openCodeSessionMeta is the _meta key with which OpenCode 2.x names its
// session on each tools/call.
const openCodeSessionMeta = "ai.opencode/sessionID"

// extractToolCall reads {name, arguments} from tools/call params (or from a
// socket request body, which carries the same keys).
func extractToolCall(params map[string]json.RawMessage) (toolCallRequest, *toolError) {
	var name string
	if raw, ok := params["name"]; !ok || json.Unmarshal(raw, &name) != nil {
		return toolCallRequest{}, invalidParams("missing 'name'")
	}
	arguments := params["arguments"]
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	var meta map[string]any
	_ = json.Unmarshal(params["_meta"], &meta)
	openCodeSession, _ := meta[openCodeSessionMeta].(string)
	return toolCallRequest{Name: name, Arguments: arguments, openCodeSession: openCodeSession}, nil
}

// handleProtocolMessage answers one MCP JSON-RPC message. It returns nil for
// notifications. callTool runs a tools/call.
func handleProtocolMessage(body map[string]json.RawMessage, callTool func(toolCallRequest) (any, error)) any {
	id := body["id"]
	var method string
	_ = json.Unmarshal(body["method"], &method)
	var params map[string]json.RawMessage
	_ = json.Unmarshal(body["params"], &params)

	switch method {
	case "initialize":
		return jsonrpcOK(id, initializeResult())
	case "notifications/initialized":
		return nil
	case "tools/list":
		return jsonrpcOK(id, map[string]any{"tools": toolRegistry()})
	case "tools/call":
		call, terr := extractToolCall(params)
		if terr != nil {
			return jsonrpcError(id, codeInternal, terr.Message)
		}
		result, err := callTool(call)
		if err != nil {
			return jsonrpcError(id, codeInternal, err.Error())
		}
		return jsonrpcOK(id, result)
	case "ping":
		return jsonrpcOK(id, map[string]any{})
	default:
		return jsonrpcError(id, -32601, "Method not found: "+method)
	}
}

func rawID(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}

func jsonrpcOK(id json.RawMessage, result any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": rawID(id), "result": result}
}

func jsonrpcError(id json.RawMessage, code int, message string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID(id),
		"error":   map[string]any{"code": code, "message": message},
	}
}

// decodeJSON decodes keeping numbers exact (json.Number).
func decodeJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// decodeObject parses one JSON value. A value that is valid JSON but not an
// object reads as an empty object.
func decodeObject(data []byte) (map[string]json.RawMessage, error) {
	var raw json.RawMessage
	if err := decodeJSON(data, &raw); err != nil {
		return nil, err
	}
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil || body == nil {
		body = map[string]json.RawMessage{}
	}
	return body, nil
}

// canonical re-encodes v with object keys sorted and no HTML escaping.
// indent "" is compact, "  " pretty.
func canonical(v any, indent string) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := decodeJSON(data, &generic); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(generic); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
