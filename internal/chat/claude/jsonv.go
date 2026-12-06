package claude

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Readers for decoded Claude stream-json lines (map[string]any, []any,
// json.Number), matching serde_json::Value's accessors: a missing key, a
// wrong type, or a non-object all read as absent.

// parseLine is serde_json::from_str::<Value>(line): numbers stay exact and
// trailing data is an error.
func parseLine(line string) (any, bool) {
	if !utf8.ValidString(line) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(line)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

func field(v any, key string) any {
	m, _ := v.(map[string]any)
	return m[key]
}

func str(v any, key string) (string, bool) {
	s, ok := field(v, key).(string)
	return s, ok
}

func strOr(v any, key, def string) string {
	if s, ok := str(v, key); ok {
		return s
	}
	return def
}

func isTrue(v any, key string) bool {
	b, ok := field(v, key).(bool)
	return ok && b
}

// asU64 is Value::as_u64: a non-negative integer that fits u64.
func asU64(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(n.String(), 10, 64)
	return u, err == nil
}

func u64Or(v any, key string, def uint64) uint64 {
	if u, ok := asU64(field(v, key)); ok {
		return u
	}
	return def
}

// asF64 is Value::as_f64: any JSON number.
func asF64(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(n.String(), 64)
	return f, err == nil
}

func array(v any, key string) []any {
	a, _ := field(v, key).([]any)
	return a
}

// value converts a decoded subtree to a model.Value (sorted keys, like
// serde_json without preserve_order). A missing field is Value::Null.
func value(v any) model.Value {
	if v == nil {
		return model.Value("null")
	}
	out, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return out
}

// compactJSON is serde_json::Value::to_string.
func compactJSON(v any) string {
	out, err := model.MarshalCompact(v)
	if err != nil {
		return "null"
	}
	return string(out)
}
