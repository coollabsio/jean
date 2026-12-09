package model

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Value is any JSON value, kept as JSON text in the canonical form earlier
// Jean versions wrote: object keys sorted, numbers re-printed in canonical
// form, strings with minimal escapes.
//
// nil means absent (an unset optional field). A JSON null is the four bytes
// `null`, a value that is present.
type Value []byte

// NewValue converts v to a Value. Give float fields the type F64: a Go
// float64 holding a whole number encodes as an integer (1, where F64
// writes 1.0).
func NewValue(v any) (Value, error) {
	data, err := marshalNoEscape(v)
	if err != nil {
		return nil, err
	}
	return canonicalValue(data)
}

// RawValue parses JSON text into a Value.
func RawValue(data []byte) (Value, error) {
	return canonicalValue(data)
}

// MarshalJSON writes the value; nil writes null.
func (v Value) MarshalJSON() ([]byte, error) {
	if len(v) == 0 {
		return []byte("null"), nil
	}
	return v, nil
}

// MarshalJSONTo is MarshalJSON for the encoder of the enclosing marshal
// call, which then checks the value once instead of once per level.
func (v Value) MarshalJSONTo(enc *jsontext.Encoder) error {
	data, _ := v.MarshalJSON()
	return enc.WriteValue(data)
}

// UnmarshalJSON parses any JSON value. null becomes `null`, not nil.
func (v *Value) UnmarshalJSON(data []byte) error {
	c, err := canonicalValue(data)
	if err != nil {
		return err
	}
	*v = c
	return nil
}

// Decode unmarshals the value into dst. A nil Value decodes as null.
func (v Value) Decode(dst any) error {
	data, _ := v.MarshalJSON()
	return json.Unmarshal(data, dst)
}

// IsNull reports whether the value is absent or JSON null.
func (v Value) IsNull() bool {
	return len(v) == 0 || string(v) == "null"
}

// Any decodes the value into Go values: objects as map[string]any, arrays
// as []any, numbers as json.Number. A nil Value is nil.
func (v Value) Any() any {
	if len(v) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(v))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil // a Value always holds valid JSON
	}
	return out
}

func canonicalValue(data []byte) (Value, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing characters")
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, tree); err != nil {
		return nil, err
	}
	return Value(buf.Bytes()), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		buf.WriteString(strconv.FormatBool(x))
	case json.Number:
		n, err := canonicalNumber(string(x))
		if err != nil {
			return err
		}
		buf.WriteString(n)
	case string:
		writeJSONString(buf, x)
	case []any:
		buf.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys) // BTreeMap<String, _> order: bytewise
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			writeJSONString(buf, k)
			buf.WriteByte(':')
			if err := writeCanonical(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		return fmt.Errorf("unexpected JSON value %T", v)
	}
	return nil
}

// canonicalNumber re-prints a JSON number in canonical form: u64 if it fits, i64
// if negative and it fits, else f64.
func canonicalNumber(s string) (string, error) {
	if !strings.ContainsAny(s, ".eE") {
		if s[0] != '-' {
			if u, err := strconv.ParseUint(s, 10, 64); err == nil {
				return strconv.FormatUint(u, 10), nil
			}
		} else if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			if i == 0 {
				return "-0.0", nil // -0 is the float -0.0
			}
			return strconv.FormatInt(i, 10), nil
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return "", fmt.Errorf("number out of range")
	}
	return formatF64(f), nil
}

// F64 is a float64 that always encodes as a float: 1.0, not Go's 1.
type F64 float64

// MarshalJSON writes the number with formatF64; NaN and infinities are null.
func (f F64) MarshalJSON() ([]byte, error) {
	return []byte(formatF64(float64(f))), nil
}

// formatF64 writes the shortest digits that round-trip, in decimal notation
// for exponents -5 < kk <= 16 and in scientific notation (1e+20, 1.5e-7)
// otherwise.
func formatF64(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null"
	}
	if f == 0 {
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	sci := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde±XX
	mant, exp, _ := strings.Cut(sci, "e")
	digits := strings.Replace(mant, ".", "", 1)
	e10, _ := strconv.Atoi(exp)
	length := len(digits)
	k := e10 - (length - 1) // f = digits * 10^k
	kk := length + k        // position of the decimal point
	var s string
	switch {
	case 0 <= k && kk <= 16:
		s = digits + strings.Repeat("0", k) + ".0"
	case 0 < kk && kk <= 16:
		s = digits[:kk] + "." + digits[kk:]
	case -5 < kk && kk <= 0:
		s = "0." + strings.Repeat("0", -kk) + digits
	case length == 1:
		s = digits + exponent(kk-1)
	default:
		s = digits[:1] + "." + digits[1:] + exponent(kk-1)
	}
	return sign + s
}

func exponent(e int) string {
	if e < 0 {
		return "e" + strconv.Itoa(e)
	}
	return "e+" + strconv.Itoa(e)
}

// writeJSONString writes s with the minimal escapes: quote, backslash, the
// short forms \b \f \n \r \t, \u00XX for other control bytes, and nothing
// else (no HTML or U+2028 escapes).
func writeJSONString(buf *bytes.Buffer, s string) {
	const hex = "0123456789abcdef"
	buf.WriteByte('"')
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		var esc string
		switch {
		case c == '"':
			esc = `\"`
		case c == '\\':
			esc = `\\`
		case c == '\b':
			esc = `\b`
		case c == '\f':
			esc = `\f`
		case c == '\n':
			esc = `\n`
		case c == '\r':
			esc = `\r`
		case c == '\t':
			esc = `\t`
		case c < 0x20:
			esc = `\u00` + string(hex[c>>4]) + string(hex[c&0xf])
		default:
			continue
		}
		buf.WriteString(s[start:i])
		buf.WriteString(esc)
		start = i + 1
	}
	buf.WriteString(s[start:])
	buf.WriteByte('"')
}
