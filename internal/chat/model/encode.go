package model

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// MarshalPretty encodes v byte for byte like serde_json::to_string_pretty,
// the format of the session files on disk.
func MarshalPretty(v any) ([]byte, error) {
	return encode(v, "  ")
}

// MarshalCompact encodes v byte for byte like serde_json::to_string, the
// format of events and command results.
func MarshalCompact(v any) ([]byte, error) {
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
	return unescapeLineSeparators(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// marshalNoEscape is json.Marshal without HTML escaping, for MarshalJSON
// methods: escaping there could not be undone by the outer encoder.
func marshalNoEscape(v any) ([]byte, error) {
	return encode(v, "")
}

// unescapeLineSeparators writes U+2028 and U+2029 raw, as serde_json does.
// Go always escapes them. A ` ` in Go output is always such an escape:
// a backslash in the text itself is encoded as `\\`.
func unescapeLineSeparators(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u202`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if b[i+1] == 'u' && i+6 <= len(b) && (string(b[i+2:i+6]) == "2028" || string(b[i+2:i+6]) == "2029") {
			r := ' '
			if b[i+5] == '9' {
				r = ' '
			}
			out = utf8.AppendRune(out, r)
			i += 5
			continue
		}
		out = append(out, b[i], b[i+1]) // any other escape pair, `\\` included
		i++
	}
	return out
}
