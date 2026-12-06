package opencode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
)

// JSON helpers shaped like serde_json::Value accessors, for the loosely
// typed OpenCode payloads of both API generations.

// parseJSON decodes JSON keeping numbers as json.Number, like
// serde_json::Value.
func parseJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing characters")
	}
	return v, nil
}

// jsonGet is serde_json's value.get(key): the field of an object, nil
// otherwise. found tells a JSON null apart from a missing key.
func jsonGet(v any, key string) (field any, found bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	field, found = m[key]
	return field, found
}

// jsonStr is value.get(key).and_then(as_str).
func jsonStr(v any, key string) (string, bool) {
	field, _ := jsonGet(v, key)
	s, ok := field.(string)
	return s, ok
}

// jsonStrOr is jsonStr with a default.
func jsonStrOr(v any, key, fallback string) string {
	if s, ok := jsonStr(v, key); ok {
		return s
	}
	return fallback
}

// jsonU64 is value.get(key).and_then(as_u64).
func jsonU64(v any, key string) (uint64, bool) {
	field, _ := jsonGet(v, key)
	n, ok := field.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

// jsonF64 is value.get(key).and_then(as_f64).
func jsonF64(v any, key string) (float64, bool) {
	field, _ := jsonGet(v, key)
	n, ok := field.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

// jsonStrings is value.get(key).and_then(as_array) with the string items.
func jsonStrings(v any, key string) ([]string, bool) {
	field, _ := jsonGet(v, key)
	arr, ok := field.([]any)
	if !ok {
		return nil, false
	}
	out := []string{}
	for _, item := range arr {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out, true
}

// isNonEmptyObject is `value.is_object() && !value.as_object().is_empty()`.
func isNonEmptyObject(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) > 0
}

// toValue converts a decoded JSON value to model.Value (sorted keys, like
// serde_json without preserve_order).
func toValue(v any) model.Value {
	value, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return value
}

// normalizedTool maps an OpenCode tool and its input to the Claude
// conventions and returns the name and the input as a model.Value.
func normalizedTool(rawName string, input any) (string, model.Value) {
	obj, _ := input.(map[string]any)
	name := normalizeTool(rawName, obj)
	return name, toValue(input)
}

// trimmedNonEmpty is `.map(str::trim).filter(|s| !s.is_empty())`.
func trimmedNonEmpty(s string) (string, bool) {
	s = strings.TrimSpace(s)
	return s, s != ""
}
