package mcpserver

import (
	"encoding/json"
	"strings"
)

// args is a tool's arguments object, decoded like a serde_json Value
// (numbers stay json.Number). A missing key and a wrong type read the same.
type args map[string]any

func parseArgs(raw json.RawMessage) args {
	var a args
	if err := decodeJSON(raw, &a); err != nil || a == nil {
		return args{}
	}
	return a
}

// str is args.get(key).and_then(as_str).
func (a args) str(key string) (string, bool) {
	s, ok := a[key].(string)
	return s, ok
}

// requireStr: Rust require_str.
func (a args) requireStr(key string) (string, error) {
	s, ok := a.str(key)
	if !ok {
		return "", invalidParams("missing or non-string '%s'", key)
	}
	return s, nil
}

// requireNonEmptyStr returns the trimmed value. Rust: require_nonempty_str.
func (a args) requireNonEmptyStr(key string) (string, error) {
	s, err := a.requireStr(key)
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", invalidParams("'%s' must be a non-empty string", key)
	}
	return s, nil
}

// optionalStr is the trimmed value, "" when missing, not a string, or blank.
// Rust: optional_str (None is "").
func (a args) optionalStr(key string) string {
	s, _ := a.str(key)
	return strings.TrimSpace(s)
}

// strOr is args.get(key).and_then(as_str).unwrap_or(def), untrimmed.
func (a args) strOr(key, def string) string {
	if s, ok := a.str(key); ok {
		return s
	}
	return def
}

// i64 is args.get(key).and_then(as_i64).
func (a args) i64(key string) (int64, bool) {
	n, ok := a[key].(json.Number)
	if !ok {
		return 0, false
	}
	v, err := n.Int64()
	return v, err == nil
}

// u64 is args.get(key).and_then(as_u64).
func (a args) u64(key string) (uint64, bool) {
	v, ok := a.i64(key)
	if !ok || v < 0 {
		return 0, false
	}
	return uint64(v), true
}

// boolean is args.get(key).and_then(as_bool).
func (a args) boolean(key string) (bool, bool) {
	b, ok := a[key].(bool)
	return b, ok
}

// validateOptionalEnum: Rust validate_optional_enum.
func (a args) validateOptionalEnum(key string, allowed []string) error {
	v := a.optionalStr(key)
	if v == "" {
		return nil
	}
	for _, x := range allowed {
		if x == v {
			return nil
		}
	}
	return invalidParams("Invalid %s: %s. Supported values: %s", key, v, strings.Join(allowed, ", "))
}

// field reads key from a decoded command result. Rust: value.get(key).
func field(v any, key string) any {
	m, _ := v.(map[string]any)
	return m[key]
}

// requireValueStr: Rust require_value_str.
func requireValueStr(v any, key string) (string, error) {
	s, ok := field(v, key).(string)
	if !ok {
		return "", internalErr("missing string field '%s' in result", key)
	}
	return s, nil
}
