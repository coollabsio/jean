package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// object is a decoded JSON object: raw members by key, plus the keys that
// appeared more than once.
type object struct {
	members map[string]json.RawMessage
	dups    map[string]bool
}

// decodeObject splits a JSON object into its raw members. name is the Rust
// type, for serde's error text.
func decodeObject(data []byte, name string) (*object, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, fmt.Errorf("invalid type: %s, expected struct %s", describeToken(tok), name)
	}
	obj := &object{members: map[string]json.RawMessage{}}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key := keyTok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		if _, seen := obj.members[key]; seen {
			if obj.dups == nil {
				obj.dups = map[string]bool{}
			}
			obj.dups[key] = true
		}
		obj.members[key] = raw
	}
	return obj, nil
}

func describeToken(tok json.Token) string {
	switch v := tok.(type) {
	case nil:
		return "null"
	case bool:
		return fmt.Sprintf("boolean `%t`", v)
	case string:
		return fmt.Sprintf("string %q", v)
	case float64:
		return fmt.Sprintf("floating point `%v`", v)
	case json.Delim:
		if v == '[' {
			return "sequence"
		}
	}
	return fmt.Sprintf("%v", tok)
}

// fieldSpec is how serde treats one struct field on input.
type fieldSpec struct {
	key      string
	alias    string // #[serde(alias)], "" for none
	required bool   // a missing key is an error
	option   bool   // Option<T>: null is None (the Go zero value)
	nullOK   bool   // the type itself accepts null (Value, Backend)
}

// lookup finds the field's raw value, with serde's duplicate-field rule: a
// key and its alias count as the same field.
func (o *object) lookup(spec fieldSpec) (json.RawMessage, bool, error) {
	raw, ok := o.members[spec.key]
	if o.dups[spec.key] {
		return nil, false, fmt.Errorf("duplicate field `%s`", spec.key)
	}
	if spec.alias != "" {
		if aliased, has := o.members[spec.alias]; has {
			if ok || o.dups[spec.alias] {
				return nil, false, fmt.Errorf("duplicate field `%s`", spec.key)
			}
			raw, ok = aliased, true
		}
	}
	if !ok && spec.required {
		return nil, false, fmt.Errorf("missing field `%s`", spec.key)
	}
	return raw, ok, nil
}

// decodeField decodes the field's key (or alias) into dst. A missing key
// leaves the default the caller set. Keys match case-sensitively and unknown
// keys are ignored, as in serde.
func decodeField[T any](obj *object, spec fieldSpec, dst *T) error {
	raw, ok, err := obj.lookup(spec)
	if err != nil || !ok {
		return err
	}
	var zero T
	*dst = zero // serde replaces the default; json.Unmarshal would merge into it
	if isNull(raw) {
		if spec.option {
			return nil
		}
		if !spec.nullOK {
			return fmt.Errorf("invalid type: null, expected field `%s`", spec.key)
		}
	}
	return json.Unmarshal(raw, dst)
}

func isNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// DefaultLabelColor is the color a legacy plain-string label gets.
const DefaultLabelColor = "#eab308"

// decodeLabelCompat is deserialize_label_compat: a plain string (the old
// format) becomes a label with the default color, an object is a LabelData,
// and anything else is None.
func decodeLabelCompat(obj *object, spec fieldSpec, dst **LabelData) error {
	raw, ok, err := obj.lookup(spec)
	if err != nil || !ok {
		return err
	}
	*dst = nil
	switch strings.TrimSpace(string(raw))[0] {
	case '"':
		var name string
		if err := json.Unmarshal(raw, &name); err != nil {
			return err
		}
		*dst = &LabelData{Name: name, Color: DefaultLabelColor}
	case '{':
		var label LabelData
		if err := json.Unmarshal(raw, &label); err != nil {
			return err
		}
		*dst = &label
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

// nonNilMapValues returns m with nil slice values replaced by empty ones, so
// they encode as [] like serde's Vec. It copies m instead of changing it.
func nonNilMapValues[K comparable, V any](m map[K][]V) map[K][]V {
	var out map[K][]V
	for k, v := range m {
		if v != nil {
			continue
		}
		if out == nil {
			out = make(map[K][]V, len(m))
			for k2, v2 := range m {
				out[k2] = v2
			}
		}
		out[k] = []V{}
	}
	if out == nil {
		return m
	}
	return out
}
