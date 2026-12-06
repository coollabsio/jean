package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
)

// Handler runs one command. args is the JSON object the client sent, with
// top-level keys already normalized to camelCase. A nil result encodes as null.
type Handler func(ctx context.Context, rt *Runtime, args json.RawMessage) (any, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Handler{}
	localOnly  = map[string]bool{}
)

// Register adds a command. Modules call it from init(). It panics on a
// duplicate name, because two handlers for one command is a programming error.
func Register(name string, h Handler) {
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, dup := registry[name]; dup {
		panic("core: duplicate command " + name)
	}
	registry[name] = h
}

// RegisterLocal adds a command that only the desktop window may call (file
// reads, dialogs, clipboard, window control). Over WebSocket it does not
// exist: Dispatch answers "Unknown command", as Rust did for Tauri-only commands.
func RegisterLocal(name string, h Handler) {
	Register(name, h)
	registryMu.Lock()
	localOnly[name] = true
	registryMu.Unlock()
}

// CommandLocal is Command for a desktop-only command (see RegisterLocal).
func CommandLocal[A, R any](name string, fn func(ctx context.Context, rt *Runtime, args A) (R, error)) {
	Command(name, fn)
	registryMu.Lock()
	localOnly[name] = true
	registryMu.Unlock()
}

// Command registers a typed handler. A is decoded from the arguments object
// (declare its fields with camelCase json tags); use struct{} for no arguments.
func Command[A, R any](name string, fn func(ctx context.Context, rt *Runtime, args A) (R, error)) {
	Register(name, func(ctx context.Context, rt *Runtime, raw json.RawMessage) (any, error) {
		var args A
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("Invalid arguments for %s: %w", name, err)
			}
		}
		return fn(ctx, rt, args)
	})
}

// CommandRequired is Command with required arguments: one listed in required
// (snake_case) that is absent or null fails with Rust's
// "Missing field: <name>" error before decoding.
func CommandRequired[A, R any](name string, required []string, fn func(ctx context.Context, rt *Runtime, args A) (R, error)) {
	Register(name, func(ctx context.Context, rt *Runtime, raw json.RawMessage) (any, error) {
		var present map[string]json.RawMessage
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &present)
		}
		for _, snake := range required {
			if v, ok := present[SnakeToCamel(snake)]; !ok || string(v) == "null" {
				return nil, fmt.Errorf("Missing field: %s", snake)
			}
		}
		var args A
		if len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("Invalid arguments for %s: %w", name, err)
			}
		}
		return fn(ctx, rt, args)
	})
}

// Commands lists every registered command name, sorted.
func Commands() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Dispatch runs a command by name. The error text for an unknown command
// matches the Rust dispatcher, because the frontend checks for it.
func Dispatch(ctx context.Context, rt *Runtime, name string, args json.RawMessage) (json.RawMessage, error) {
	registryMu.RLock()
	h, ok := registry[name]
	if localOnly[name] && !IsLocal(ctx) {
		ok = false
	}
	registryMu.RUnlock()
	if !ok {
		log.Printf("unported command: %s", name)
		return nil, fmt.Errorf("Unknown command: %s", name)
	}
	normalized, err := camelizeKeys(args)
	if err != nil {
		return nil, fmt.Errorf("Invalid arguments for %s: %w", name, err)
	}
	result, err := runHandler(ctx, rt, h, normalized)
	if err != nil {
		return nil, err
	}
	if raw, ok := result.(json.RawMessage); ok {
		return raw, nil
	}
	data, err := marshalResult(result)
	if err != nil {
		return nil, fmt.Errorf("Serialization error: %w", err)
	}
	return data, nil
}

// marshalResult encodes like serde_json: no HTML escaping of <, > and &.
func marshalResult(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// runHandler turns a panic in one command into an error for that call only.
func runHandler(ctx context.Context, rt *Runtime, h Handler, args json.RawMessage) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("Command task failed: %v", p)
		}
	}()
	return h(ctx, rt, args)
}

// camelizeKeys rewrites top-level snake_case keys to camelCase. When both
// forms are present the camelCase value wins, as Rust's field() helper did.
func camelizeKeys(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || raw[0] != '{' {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	changed := false
	for k, v := range obj {
		if !strings.Contains(k, "_") {
			continue
		}
		changed = true
		delete(obj, k)
		camel := SnakeToCamel(k)
		if _, exists := obj[camel]; !exists {
			obj[camel] = v
		}
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(obj)
}

// SnakeToCamel converts "worktree_id" to "worktreeId".
func SnakeToCamel(s string) string {
	var b strings.Builder
	upper := false
	for i, r := range s {
		if r == '_' && i > 0 {
			upper = true
			continue
		}
		if upper && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		upper = false
		b.WriteRune(r)
	}
	return b.String()
}

type localKey struct{}

// WithLocal marks ctx as a call from the desktop window in this process. Only
// such calls reach commands registered with RegisterLocal/CommandLocal.
func WithLocal(ctx context.Context) context.Context {
	return context.WithValue(ctx, localKey{}, true)
}

// IsLocal reports whether ctx comes from the desktop window.
func IsLocal(ctx context.Context) bool {
	v, _ := ctx.Value(localKey{}).(bool)
	return v
}

type clientKey struct{}

// ClientID names the UI client that sent a command: "native" for the desktop
// window, "ws:<n>" for a WebSocket connection.
type ClientID string

// WithClient attaches the calling client to ctx.
func WithClient(ctx context.Context, id ClientID) context.Context {
	return context.WithValue(ctx, clientKey{}, id)
}

// ClientFrom returns the calling client, or "" outside a client call.
func ClientFrom(ctx context.Context) ClientID {
	id, _ := ctx.Value(clientKey{}).(ClientID)
	return id
}
