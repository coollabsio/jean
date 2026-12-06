package preferences

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// fieldSpec is how one struct field decodes from JSON.
type fieldSpec struct {
	key      string
	alias    string // older key name, "" for none
	required bool   // a missing key is an error
	nullable bool   // null is allowed
}

// decodeObject splits a JSON object into its raw members.
func decodeObject(data []byte, name string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("invalid type: null, expected struct %s", name)
	}
	return obj, nil
}

// decodeField decodes obj[spec.key] (or its alias) into dst. A missing
// optional key leaves dst at the default the caller already set. Keys match
// case-sensitively, unlike json.Unmarshal into a struct.
func decodeField[T any](obj map[string]json.RawMessage, spec fieldSpec, dst *T) error {
	raw, ok := obj[spec.key]
	if spec.alias != "" {
		if aliased, has := obj[spec.alias]; has {
			if ok {
				return fmt.Errorf("duplicate field `%s`", spec.key)
			}
			raw, ok = aliased, true
		}
	}
	if !ok {
		if spec.required {
			return fmt.Errorf("missing field `%s`", spec.key)
		}
		return nil
	}
	if !spec.nullable && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fmt.Errorf("invalid type: null, expected a value for field `%s`", spec.key)
	}
	// Replace the default: json.Unmarshal would merge into a default map.
	var zero T
	*dst = zero
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("field `%s`: %w", spec.key, err)
	}
	return nil
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// marshalPretty encodes with a two-space indent and no HTML escaping (Go escapes <, >, & by default; prompts contain them).
func marshalPretty(v any) ([]byte, error) {
	return encode(v, "  ")
}

// marshalCompact encodes without indent or HTML escaping.
func marshalCompact(v any) ([]byte, error) {
	return encode(v, "")
}

func encode(v any, indent string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
