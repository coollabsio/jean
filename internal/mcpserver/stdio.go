package mcpserver

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The stdio MCP helper. A coding agent launches Jean with StdioArg as an MCP
// server; this process answers initialize/tools/list itself and forwards
// each tools/call to the running Jean over the local socket.

const (
	// responseTimeout is the default wait for the parent's answer.
	responseTimeout = 120 * time.Second
	// permissionPromptTimeout: live permission prompts wait for the user;
	// the parent denies them when the run stops, so this only guards
	// against a lost parent.
	permissionPromptTimeout = 24 * time.Hour
	socketWriteTimeout      = 30 * time.Second
)

func responseTimeoutFor(toolName string) time.Duration {
	if toolName == ClaudePermissionPromptTool {
		return permissionPromptTimeout
	}
	return responseTimeout
}

// RunStdioServer is the StdioArg host mode: it serves MCP on stdin/stdout.
func RunStdioServer([]string) error {
	return serveStdio(os.Stdin, os.Stdout, proxyToolCall)
}

// serveStdio handles one JSON-RPC message per line. A client that closes
// its end ends the session; that is not a failure (issue #894).
func serveStdio(input io.Reader, output io.Writer, proxy func(toolCallRequest) (any, error)) error {
	reader := bufio.NewReader(input)
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil && readErr != io.EOF {
			return fmt.Errorf("Failed to read stdin: %w", readErr)
		}
		if strings.TrimSpace(line) != "" {
			if response := handleStdioMessage([]byte(line), proxy); response != nil {
				if err := writeResponse(output, response); err != nil {
					if isBrokenPipe(err) {
						return nil
					}
					return fmt.Errorf("Failed to write stdout: %w", err)
				}
			}
		}
		if readErr == io.EOF {
			return nil
		}
	}
}

// isBrokenPipe: the client closed stdout (EPIPE; ERROR_BROKEN_PIPE or
// ERROR_NO_DATA on Windows).
func isBrokenPipe(err error) bool {
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, os.ErrClosed) {
		return true
	}
	var errno syscall.Errno
	return runtime.GOOS == "windows" && errors.As(err, &errno) && (errno == 109 || errno == 232)
}

func writeResponse(output io.Writer, response any) error {
	encoded, err := canonical(response, "")
	if err != nil {
		return err
	}
	_, err = output.Write(append(encoded, '\n'))
	return err
}

func handleStdioMessage(line []byte, proxy func(toolCallRequest) (any, error)) any {
	body, err := decodeObject(line)
	if err != nil {
		return jsonrpcError(nil, -32700, "Parse error: "+err.Error())
	}
	return handleProtocolMessage(body, proxy)
}

// parentConnection is the socket, token and calling session of the Jean app
// this process talks to. A chat run gives its helper a run token
// (RunTokenEnv). Other helpers, started from installed CLI configs, read the
// socket token from the file next to the socket, so those configs hold no
// secret.
func parentConnection() (socket, token, source string, err error) {
	socket, ok := os.LookupEnv(SocketEnv)
	if !ok {
		return "", "", "", fmt.Errorf("Missing %s", SocketEnv)
	}
	token = strings.TrimSpace(os.Getenv(RunTokenEnv))
	if token == "" {
		data, err := os.ReadFile(TokenPath(socket))
		if err != nil {
			return "", "", "", fmt.Errorf("Failed to read Jean MCP token (is Jean running?): %v", err)
		}
		token = strings.TrimSpace(string(data))
	}
	configured, hasConfigured := os.LookupEnv(SessionEnv)
	inherited, hasInherited := os.LookupEnv(SessionIDEnv)
	return socket, token, callingSession(optional(configured, hasConfigured), optional(inherited, hasInherited)), nil
}

func optional(v string, ok bool) *string {
	if !ok {
		return nil
	}
	return &v
}

// callingSession picks the session to report as the caller. The persistent
// (global) Jean MCP config carries only a "manual-*" label. A native CLI
// session that Jean starts in a terminal inherits the real session id
// through the environment, so prefer it there.
func callingSession(configured, inherited *string) string {
	if configured != nil && *configured == "" {
		configured = nil
	}
	isLabel := configured == nil || *configured == "anon" || strings.HasPrefix(*configured, "manual-")
	if inherited != nil && strings.TrimSpace(*inherited) != "" && isLabel {
		return *inherited
	}
	if configured != nil {
		return *configured
	}
	return "anon"
}

func proxyToolCall(call toolCallRequest) (any, error) {
	socket, token, source, err := parentConnection()
	if err != nil {
		return nil, err
	}
	var depth uint32
	if v, err := strconv.ParseUint(os.Getenv(DepthEnv), 10, 32); err == nil {
		depth = uint32(v)
	}
	return proxyToParent(socket, responseTimeoutFor(call.Name), map[string]any{
		"token":     token,
		"source":    source,
		"depth":     depth,
		"name":      call.Name,
		"arguments": call.Arguments,
	})
}

func proxyToParent(socket string, timeout time.Duration, request any) (any, error) {
	conn, err := net.Dial("unix", socket)
	if err != nil {
		return nil, fmt.Errorf("Failed to connect Jean MCP socket %s: %v", socket, err)
	}
	defer conn.Close()
	encoded, err := canonical(request, "")
	if err != nil {
		return nil, fmt.Errorf("Failed to encode Jean MCP socket request: %v", err)
	}
	_ = conn.SetWriteDeadline(time.Now().Add(socketWriteTimeout))
	if _, err := conn.Write(append(encoded, '\n')); err != nil {
		return nil, fmt.Errorf("Failed to write Jean MCP socket: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	line, err := readLine(bufio.NewReader(conn))
	if err != nil {
		return nil, fmt.Errorf("Failed to read Jean MCP socket response: %v", err)
	}
	var response map[string]any
	if err := decodeJSON(line, &response); err != nil {
		return nil, fmt.Errorf("Failed to parse Jean MCP socket response: %v", err)
	}
	if msg, ok := parentErrorMessage(response); ok {
		return nil, errors.New(msg)
	}
	return response["result"], nil
}

// parentErrorMessage reads the error of a socket response: a plain string
// ({"error":"unauthorized"}) or a JSON-RPC error object.
func parentErrorMessage(response map[string]any) (string, bool) {
	raw, ok := response["error"]
	if !ok {
		return "", false
	}
	switch e := raw.(type) {
	case string:
		return e, true
	case map[string]any:
		if msg, ok := e["message"].(string); ok {
			return msg, true
		}
	}
	encoded, _ := canonical(raw, "")
	return string(encoded), true
}
