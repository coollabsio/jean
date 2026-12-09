package model

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"unicode/utf8"
)

// MarshalPretty encodes v as indented JSON, byte for byte the format of the
// session files on disk.
func MarshalPretty(v any) ([]byte, error) {
	return encode(v, "  ")
}

// MarshalCompact encodes v as compact JSON, byte for byte the format of
// events and command results.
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

// marshalNoEscape is json.Marshal without HTML escaping.
func marshalNoEscape(v any) ([]byte, error) {
	return encode(v, "")
}

// marshalTo writes v into the encoder of the enclosing marshal call, with
// that call's options. MarshalJSONTo methods use it: a MarshalJSON method
// returns bytes that every enclosing level validates and copies again.
func marshalTo(enc *jsontext.Encoder, v any) error {
	return jsonv2.MarshalEncode(enc, v)
}

// unescapeLineSeparators writes U+2028 and U+2029 raw, as the files on disk
// have them.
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
