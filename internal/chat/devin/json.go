package devin

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"

	"github.com/coollabsio/jean/internal/chat/model"
)

// ACP messages are decoded into generic JSON trees (map[string]any, []any,
// json.Number), the shape of Rust's serde_json::Value. The helpers below
// mirror the Value accessors devin.rs uses: get/pointer return nil for a
// missing key or a non-object, as Value indexing returns Null.

// parseJSON decodes one JSON document. ok is false for invalid JSON or
// trailing data, as serde_json::from_str rejects both.
func parseJSON(text string) (any, bool) {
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

// lookup returns the field of an object and whether it is present.
func lookup(v any, key string) (any, bool) {
	object, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	field, ok := object[key]
	return field, ok
}

func get(v any, key string) any {
	field, _ := lookup(v, key)
	return field
}

// getFirst returns the first present key: Rust's
// value.get(a).or_else(|| value.get(b)). A present null counts.
func getFirst(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if field, ok := lookup(v, key); ok {
			return field, true
		}
	}
	return nil, false
}

// pointer follows object keys, like Value::pointer on objects.
func pointer(v any, keys ...string) any {
	for _, key := range keys {
		v = get(v, key)
	}
	return v
}

func asString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func isString(v any, want string) bool {
	s, ok := v.(string)
	return ok && s == want
}

func isTrue(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

func asArray(v any) ([]any, bool) {
	array, ok := v.([]any)
	return array, ok
}

func asInt64(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	return i, err == nil
}

func asUint64(v any) uint64 {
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

// encode writes v as serde_json does: keys sorted, Rust number format. v is
// a tree from parseJSON or built from maps, slices, strings, and numbers,
// which always encodes.
func encode(v any) string {
	value, err := model.NewValue(v)
	if err != nil {
		return "null"
	}
	return string(value)
}

func toValue(v any) model.Value {
	return model.Value(encode(v))
}

// jsonError is the decoder's message for invalid JSON.
func jsonError(data []byte) string {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err.Error()
	}
	return "trailing characters"
}
