package grok

import (
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
)

// cmdOutput mirrors std::process::Output: a non-zero exit is not an error.
type cmdOutput struct {
	Stdout, Stderr []byte
	Success        bool
}

// runOutput runs cmd like Rust's Command::output(). The error is set only
// when the process could not be started or waited for.
func runOutput(cmd *exec.Cmd) (cmdOutput, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return cmdOutput{}, err
	}
	return cmdOutput{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Success: err == nil}, nil
}

// decodeJSON parses data into generic values, keeping numbers exact.
func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing characters")
	}
	return v, nil
}

// compactJSON serializes v like serde_json::to_string on a Value: compact,
// object keys sorted, no HTML escaping.
func compactJSON(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// lookup returns obj[key] when v is an object that has key.
func lookup(v any, key string) (any, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	val, ok := obj[key]
	return val, ok
}

// firstPresent mirrors `get(a).or_else(|| get(b))`: the first key that is
// present wins, whatever its type.
func firstPresent(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if val, ok := lookup(v, key); ok {
			return val, true
		}
	}
	return nil, false
}

func asString(v any, ok bool) (string, bool) {
	if !ok {
		return "", false
	}
	s, isString := v.(string)
	return s, isString
}
