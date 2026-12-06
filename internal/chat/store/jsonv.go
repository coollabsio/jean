package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Readers for decoded JSON trees (map[string]any, []any, json.Number),
// matching serde_json::Value's accessors: a missing key, a wrong type, or a
// non-object all read as absent.

// decodeJSONValue parses one JSON value like serde_json::from_str::<Value>:
// numbers stay exact and trailing data is an error.
func decodeJSONValue(data []byte) (any, error) {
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

// parseLine is serde_json::from_str::<Value>(line); invalid UTF-8 cannot
// reach it in Rust (the line reader rejects it), so it fails here too.
func parseLine(line string) (any, bool) {
	if !utf8.ValidString(line) {
		return nil, false
	}
	v, err := decodeJSONValue([]byte(line))
	return v, err == nil
}

// jsonField is value.get(key): nil when v is not an object or lacks key.
func jsonField(v any, key string) any {
	m, _ := v.(map[string]any)
	return m[key]
}

// jsonHas reports whether v is an object with key (even when it is null).
func jsonHas(v any, key string) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	_, ok = m[key]
	return ok
}

func jsonStr(v any, key string) (string, bool) {
	s, ok := jsonField(v, key).(string)
	return s, ok
}

// jsonStrOr is get(key).and_then(as_str).unwrap_or(def).
func jsonStrOr(v any, key, def string) string {
	if s, ok := jsonStr(v, key); ok {
		return s
	}
	return def
}

func jsonBool(v any, key string) (bool, bool) {
	b, ok := jsonField(v, key).(bool)
	return b, ok
}

// jsonTrue is get(key).and_then(as_bool) == Some(true).
func jsonTrue(v any, key string) bool {
	b, ok := jsonBool(v, key)
	return ok && b
}

// jsonU64 is get(key).and_then(as_u64): a non-negative integer literal that
// fits in u64 (serde_json reads 1.0 and 1e3 as floats).
func jsonU64(v any, key string) (uint64, bool) {
	n, ok := jsonField(v, key).(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

func jsonArr(v any, key string) ([]any, bool) {
	a, ok := jsonField(v, key).([]any)
	return a, ok
}

// toValue converts a decoded tree back to a model.Value (canonical serde
// form). A nil tree is JSON null.
func toValue(v any) model.Value {
	if v == nil {
		return model.Value("null")
	}
	value, err := model.NewValue(v)
	if err != nil {
		return model.Value("null")
	}
	return value
}

// compactLine encodes v like serde_json's Display for a json! value: compact,
// with object keys sorted.
func compactLine(v any) string {
	return string(toValue(v))
}

// rustLine is one line as Rust's BufRead::lines yields it: ok is false
// where Rust returns an Err because the line is not valid UTF-8.
type rustLine struct {
	text string
	ok   bool
}

// readRustLines splits r like Rust's BufRead::lines, reading at most limit
// lines (all when limit <= 0). "\n" or "\r\n" ends a line, and a final line
// without a newline counts.
func readRustLines(r io.Reader, limit int) ([]rustLine, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	var lines []rustLine
	for limit <= 0 || len(lines) < limit {
		b, err := br.ReadBytes('\n')
		if len(b) > 0 {
			if err == nil { // ended in '\n': drop it and a '\r' before it
				b = bytes.TrimSuffix(b[:len(b)-1], []byte("\r"))
			}
			lines = append(lines, rustLine{text: string(b), ok: utf8.Valid(b)})
		}
		if err == io.EOF {
			return lines, nil
		}
		if err != nil {
			return lines, err
		}
	}
	return lines, nil
}
