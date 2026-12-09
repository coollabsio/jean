package acpwire

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"

	"github.com/coollabsio/jean/internal/chat/model"
)

// ACP messages are decoded into generic JSON trees (map[string]any, []any,
// json.Number). In the helpers below, Get and Pointer return nil for a missing
// key or a non-object.

// ParseJSON decodes one JSON document. ok is false for invalid JSON or
// trailing data.
func ParseJSON(text string) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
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

// Lookup returns the field of an object and whether it is present.
func Lookup(v any, key string) (any, bool) {
	object, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	field, ok := object[key]
	return field, ok
}

func Get(v any, key string) any {
	field, _ := Lookup(v, key)
	return field
}

// GetFirst returns the value of the first present key. A present null
// counts.
func GetFirst(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if field, ok := Lookup(v, key); ok {
			return field, true
		}
	}
	return nil, false
}

// Pointer follows object keys.
func Pointer(v any, keys ...string) any {
	for _, key := range keys {
		v = Get(v, key)
	}
	return v
}

func AsString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func IsString(v any, want string) bool {
	s, ok := v.(string)
	return ok && s == want
}

func IsTrue(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

func AsArray(v any) ([]any, bool) {
	array, ok := v.([]any)
	return array, ok
}

func AsInt64(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

func AsUint64(v any) uint64 {
	n, ok := v.(json.Number)
	if !ok {
		return 0
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	if err != nil {
		return 0
	}
	return u
}

// Encode writes v as compact JSON with sorted keys. v is
// a tree from ParseJSON or built from maps, slices, strings, and numbers,
// which always encodes.
func Encode(v any) string {
	value, err := model.NewValue(v)
	if err != nil {
		return "null"
	}
	return string(value)
}

func ToValue(v any) model.Value {
	return model.Value(Encode(v))
}

// JSONError is the decoder's message for invalid JSON.
func JSONError(data []byte) string {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err.Error()
	}
	return "trailing characters"
}
