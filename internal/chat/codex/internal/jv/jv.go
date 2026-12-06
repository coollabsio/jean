// Package jv reads and writes decoded JSON trees the way the Rust Codex code
// uses serde_json::Value. A tree is what Decode returns: map[string]any,
// []any, string, bool, json.Number, or nil. Accessors follow serde_json's
// Value methods: a missing key, a wrong type, or a non-object reads as
// absent. Build values to send with map[string]any and []any; Marshal writes
// them like serde_json::to_string (sorted keys, no HTML escaping).
package jv

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Decode parses one JSON value like serde_json::from_slice::<Value>: numbers
// stay exact (json.Number) and trailing data is an error.
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing characters")
	}
	return v, nil
}

// DecodeString is Decode for a line of text; ok is false when it is not JSON.
func DecodeString(s string) (any, bool) {
	v, err := Decode([]byte(s))
	return v, err == nil
}

// Normalize converts any Go value (structs, typed maps, json.RawMessage,
// model.Value) into a tree, through its JSON encoding. A tree comes back
// unchanged in content.
func Normalize(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case map[string]any, []any, string, bool, json.Number:
		return t
	}
	data, err := model.MarshalCompact(v)
	if err != nil {
		return nil
	}
	out, err := Decode(data)
	if err != nil {
		return nil
	}
	return out
}

// Marshal writes v like serde_json::to_string. It never fails for a tree;
// for a value that cannot encode it returns "null".
func Marshal(v any) string {
	data, err := model.MarshalCompact(v)
	if err != nil {
		return "null"
	}
	return string(data)
}

// Pretty writes v like serde_json::to_string_pretty.
func Pretty(v any) string {
	data, err := model.MarshalPretty(v)
	if err != nil {
		return "null"
	}
	return string(data)
}

// ToValue converts a tree into a model.Value (serde_json::Value field).
func ToValue(v any) model.Value {
	out, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return out
}

// FromValue decodes a model.Value into a tree (nil Value → nil).
func FromValue(v model.Value) any { return v.Any() }

// Get is value.get(key): nil when v is not an object or lacks key.
func Get(v any, key string) any {
	m, _ := v.(map[string]any)
	return m[key]
}

// Has reports whether v is an object with key (even when its value is null).
func Has(v any, key string) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	_, ok = m[key]
	return ok
}

// Path is v.get(k1).and_then(|v| v.get(k2))...: nil when any step is absent.
func Path(v any, keys ...string) any {
	for _, k := range keys {
		v = Get(v, k)
		if v == nil {
			return nil
		}
	}
	return v
}

// Index is value.get(i) for an array.
func Index(v any, i int) any {
	a, _ := v.([]any)
	if i < 0 || i >= len(a) {
		return nil
	}
	return a[i]
}

// AsStr is as_str.
func AsStr(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// AsBool is as_bool.
func AsBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

// AsArr is as_array.
func AsArr(v any) ([]any, bool) {
	a, ok := v.([]any)
	return a, ok
}

// AsObj is as_object.
func AsObj(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

// AsU64 is as_u64: a non-negative integer that fits u64.
func AsU64(v any) (uint64, bool) {
	switch n := v.(type) {
	case json.Number:
		u, err := strconv.ParseUint(string(n), 10, 64)
		return u, err == nil
	case uint64:
		return n, true
	case int:
		return uint64(n), n >= 0
	case int64:
		return uint64(n), n >= 0
	case float64:
		if n >= 0 && n == math.Trunc(n) && n <= math.MaxUint64 {
			return uint64(n), true
		}
	}
	return 0, false
}

// AsI64 is as_i64.
func AsI64(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := strconv.ParseInt(string(n), 10, 64)
		return i, err == nil
	case int64:
		return n, true
	case int:
		return int64(n), true
	case uint64:
		return int64(n), n <= math.MaxInt64
	case float64:
		if n == math.Trunc(n) && n >= math.MinInt64 && n <= math.MaxInt64 {
			return int64(n), true
		}
	}
	return 0, false
}

// AsF64 is as_f64: any number.
func AsF64(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(string(n), 64)
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint64:
		return float64(n), true
	}
	return 0, false
}

// Str is get(key).and_then(as_str).
func Str(v any, key string) (string, bool) { return AsStr(Get(v, key)) }

// StrOr is get(key).and_then(as_str).unwrap_or(def).
func StrOr(v any, key, def string) string {
	if s, ok := Str(v, key); ok {
		return s
	}
	return def
}

// Bool is get(key).and_then(as_bool).
func Bool(v any, key string) (bool, bool) { return AsBool(Get(v, key)) }

// True is get(key).and_then(as_bool) == Some(true).
func True(v any, key string) bool {
	b, ok := Bool(v, key)
	return ok && b
}

// U64 is get(key).and_then(as_u64).
func U64(v any, key string) (uint64, bool) { return AsU64(Get(v, key)) }

// I64 is get(key).and_then(as_i64).
func I64(v any, key string) (int64, bool) { return AsI64(Get(v, key)) }

// F64 is get(key).and_then(as_f64).
func F64(v any, key string) (float64, bool) { return AsF64(Get(v, key)) }

// Arr is get(key).and_then(as_array) (nil when absent).
func Arr(v any, key string) []any {
	a, _ := AsArr(Get(v, key))
	return a
}

// Obj is get(key).and_then(as_object) (nil when absent).
func Obj(v any, key string) map[string]any {
	m, _ := AsObj(Get(v, key))
	return m
}

// IsNull reports a JSON null or absent value.
func IsNull(v any) bool { return v == nil }

// First is v.get(k1).or_else(|| v.get(k2))...: the value of the first key
// present on the object (a present null stops the search and reads as nil).
func First(v any, keys ...string) any {
	for _, k := range keys {
		if Has(v, k) {
			return Get(v, k)
		}
	}
	return nil
}

// Clone deep-copies a tree (serde_json::Value::clone).
func Clone(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = Clone(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = Clone(val)
		}
		return out
	}
	return v
}
