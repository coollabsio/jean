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

// JSON helpers for the loosely typed OpenCode payloads of both API
// generations.

// parseJSON decodes JSON keeping numbers as json.Number.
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

// jsonGet returns the field of an object, nil otherwise. found tells a JSON
// null apart from a missing key.
func jsonGet(v any, key string) (field any, found bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	field, found = m[key]
	return field, found
}

// jsonStr is the string at key.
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

// jsonU64 is the uint64 at key.
func jsonU64(v any, key string) (uint64, bool) {
	field, _ := jsonGet(v, key)
	n, ok := field.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

// jsonF64 is the number at key as a float64.
func jsonF64(v any, key string) (float64, bool) {
	field, _ := jsonGet(v, key)
	n, ok := field.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

// jsonStrings is the string items of the array at key.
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

// isNonEmptyObject reports an object with at least one key.
func isNonEmptyObject(v any) bool {
	m, ok := v.(map[string]any)
	return ok && len(m) > 0
}

// toValue converts a decoded JSON value to model.Value (sorted keys).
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

// trimmedNonEmpty is s trimmed; ok is false when nothing is left.
func trimmedNonEmpty(s string) (string, bool) {
	s = strings.TrimSpace(s)
	return s, s != ""
}
