package jeanmcp

// Span-based JSONC patching: edits replace only the
// bytes of the property they change, so comments elsewhere survive.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// prettyJSON encodes v with sorted map keys, two-space indent and no HTML
// escaping, the same layout earlier Jean versions wrote.
func prettyJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func validateJSONC(content, path string) error {
	cleaned := stripTrailingCommas(stripJSONCComments(content))
	var v any
	if err := json.Unmarshal([]byte(cleaned), &v); err != nil {
		return fmt.Errorf("Invalid JSONC for %s: %v", path, err)
	}
	return nil
}

// parseJSONC parses JSONC (comments, trailing commas) into a generic value.
func parseJSONC(content string) (any, error) {
	var v any
	err := json.Unmarshal([]byte(stripTrailingCommas(stripJSONCComments(content))), &v)
	return v, err
}

// nestUnderPath wraps value in one object per segment of the dot path containerKey.
func nestUnderPath(containerKey string, value any) any {
	segments := strings.Split(containerKey, ".")
	for i := len(segments) - 1; i >= 0; i-- {
		value = map[string]any{segments[i]: value}
	}
	return value
}

type objectSpan struct{ open, close int }

type propertySpan struct{ keyStart, valueStart, valueEnd int }

type valueSpan struct{ start, end int }

// patchJSONCObjectProperty sets containerKey.serverKey by source span so
// comments survive. containerKey may be a dot path ("mcp.servers"); missing
// containers are created.
func patchJSONCObjectProperty(input, containerKey, serverKey string, value any) (string, error) {
	if err := validateJSONC(input, "input config"); err != nil {
		return "", err
	}
	object, ok := findRootObject(input)
	if !ok {
		return "", errors.New("Config root must be an object")
	}
	valuePretty := prettyJSON(value)
	if valuePretty == "" {
		valuePretty = "{}"
	}

	segments := strings.Split(containerKey, ".")
	for idx, segment := range segments {
		container, found := findProperty(input, object.open+1, object.close, segment)
		if !found {
			var nested any = map[string]any{serverKey: value}
			if rest := strings.Join(segments[idx+1:], "."); rest != "" {
				nested = nestUnderPath(rest, nested)
			}
			containerValue := prettyJSON(nested)
			if containerValue == "" {
				containerValue = "{}"
			}
			property := fmt.Sprintf("\"%s\": %s", segment, containerValue)
			return insertPropertyInsideObject(input, object, property), nil
		}
		span, ok := findValueSpan(input, container.valueStart)
		if !ok {
			return "", fmt.Errorf("Could not locate %s value", segment)
		}
		if b, ok := byteAt(input, span.start); !ok || b != '{' {
			return "", fmt.Errorf("%s must be an object", segment)
		}
		object = objectSpan{open: span.start, close: span.end - 1}
	}
	return patchPropertyInsideObject(input, object, serverKey, valuePretty), nil
}

func patchPropertyInsideObject(input string, object objectSpan, key, valuePretty string) string {
	childIndent := objectChildIndent(input, object)
	replacement := fmt.Sprintf("\"%s\": %s", key, indentMultiline(valuePretty, childIndent))
	if existing, ok := findProperty(input, object.open+1, object.close, key); ok {
		return input[:existing.keyStart] + replacement + input[existing.valueEnd:]
	}
	return insertPropertyInsideObject(input, object, replacement)
}

func insertPropertyInsideObject(input string, object objectSpan, property string) string {
	childIndent := objectChildIndent(input, object)
	baseIndent := objectBaseIndent(input, object.open)
	property = indentMultiline(property, childIndent)
	prefix := "\n"
	if last, ok := objectLastSignificantByte(input, object); ok && last != ',' {
		prefix = ",\n"
	}
	return input[:object.close] + prefix + childIndent + property + "\n" + baseIndent + input[object.close:]
}

// indentMultiline indents every line after the first. A trailing newline is
// dropped and "\r\n" counts as one line break.
func indentMultiline(value, indent string) string {
	value = strings.TrimSuffix(value, "\n")
	lines := strings.Split(value, "\n")
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if i > 0 {
			line = indent + line
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

func findRootObject(input string) (objectSpan, bool) {
	i := skipWSComments(input, 0)
	if b, ok := byteAt(input, i); !ok || b != '{' {
		return objectSpan{}, false
	}
	end, ok := matchingCompoundEnd(input, i)
	if !ok {
		return objectSpan{}, false
	}
	return objectSpan{open: i, close: end}, true
}

func findProperty(input string, start, end int, key string) (propertySpan, bool) {
	i := start
	for i < end {
		i = skipWSComments(input, i)
		if i >= end {
			return propertySpan{}, false
		}
		switch input[i] {
		case '}':
			return propertySpan{}, false
		case ',':
			i++
			continue
		case '"':
		default:
			i++
			continue
		}
		keyStart := i
		decoded, keyEnd, ok := parseJSONString(input, i)
		if !ok {
			return propertySpan{}, false
		}
		colon := skipWSComments(input, keyEnd)
		if b, ok := byteAt(input, colon); !ok || b != ':' {
			i = keyEnd
			continue
		}
		valueStart := skipWSComments(input, colon+1)
		value, ok := findValueSpan(input, valueStart)
		if !ok {
			return propertySpan{}, false
		}
		if decoded == key {
			return propertySpan{keyStart: keyStart, valueStart: valueStart, valueEnd: value.end}, true
		}
		i = value.end
	}
	return propertySpan{}, false
}

func findValueSpan(input string, start int) (valueSpan, bool) {
	b, ok := byteAt(input, start)
	if !ok {
		return valueSpan{}, false
	}
	switch b {
	case '{', '[':
		end, ok := matchingCompoundEnd(input, start)
		if !ok {
			return valueSpan{}, false
		}
		return valueSpan{start: start, end: end + 1}, true
	case '"':
		_, end, ok := parseJSONString(input, start)
		if !ok {
			return valueSpan{}, false
		}
		return valueSpan{start: start, end: end}, true
	}
	i := start
	for i < len(input) {
		c := input[i]
		if c == ',' || c == '}' || c == ']' {
			break
		}
		if c == '/' && i+1 < len(input) && (input[i+1] == '/' || input[i+1] == '*') {
			break
		}
		i++
	}
	for i > start && isASCIISpace(input[i-1]) {
		i--
	}
	return valueSpan{start: start, end: i}, true
}

// skipComment skips a // or /* comment starting at i. ok is false when i does
// not start a comment.
func skipComment(input string, i int) (int, bool) {
	if i+1 >= len(input) || input[i] != '/' {
		return i, false
	}
	switch input[i+1] {
	case '/':
		i += 2
		for i < len(input) && input[i] != '\n' {
			i++
		}
		return i, true
	case '*':
		i += 2
		for i+1 < len(input) && !(input[i] == '*' && input[i+1] == '/') {
			i++
		}
		return i + 2, true
	}
	return i, false
}

func matchingCompoundEnd(input string, open int) (int, bool) {
	openB, ok := byteAt(input, open)
	if !ok {
		return 0, false
	}
	var closeB byte
	switch openB {
	case '{':
		closeB = '}'
	case '[':
		closeB = ']'
	default:
		return 0, false
	}
	depth := 0
	i := open
	for i < len(input) {
		c := input[i]
		if c == '"' {
			_, end, ok := parseJSONString(input, i)
			if !ok {
				return 0, false
			}
			i = end
			continue
		}
		if next, ok := skipComment(input, i); ok {
			i = next
			continue
		}
		switch c {
		case openB:
			depth++
		case closeB:
			depth--
			if depth == 0 {
				return i, true
			}
		}
		i++
	}
	return 0, false
}

// parseJSONString returns the decoded string starting at the quote at start
// and the index after its closing quote.
func parseJSONString(input string, start int) (string, int, bool) {
	var out strings.Builder
	i := start + 1
	for i < len(input) {
		b := input[i]
		if b == '\\' {
			out.WriteByte('\\')
			i++
			if i < len(input) {
				out.WriteByte(input[i])
				i++
			}
			continue
		}
		if b == '"' {
			var decoded string
			if json.Unmarshal([]byte(input[start:i+1]), &decoded) != nil {
				decoded = out.String()
			}
			return decoded, i + 1, true
		}
		out.WriteByte(b)
		i++
	}
	return "", 0, false
}

func skipWSComments(input string, i int) int {
	for {
		for i < len(input) && isASCIISpace(input[i]) {
			i++
		}
		next, ok := skipComment(input, i)
		if !ok {
			return i
		}
		i = next
	}
}

func objectBaseIndent(input string, open int) string {
	nl := strings.LastIndexByte(input[:open], '\n')
	if nl < 0 {
		return ""
	}
	line := input[nl+1 : open]
	n := 0
	for n < len(line) && (line[n] == ' ' || line[n] == '\t') {
		n++
	}
	return line[:n]
}

func objectChildIndent(input string, object objectSpan) string {
	i := object.open + 1
	for i < object.close && i < len(input) {
		switch input[i] {
		case '\n':
			lineStart := i + 1
			j := lineStart
			for j < object.close && (input[j] == ' ' || input[j] == '\t') {
				j++
			}
			if j < object.close && input[j] != '\n' && input[j] != '\r' && input[j] != '}' {
				return input[lineStart:j]
			}
			i = j
		case '"':
			return objectBaseIndent(input, object.open) + "  "
		default:
			i++
		}
	}
	return objectBaseIndent(input, object.open) + "  "
}

// objectLastSignificantByte is the last byte inside the object that is not
// whitespace or a comment ('"' for a string). ok is false for an empty object.
func objectLastSignificantByte(input string, object objectSpan) (byte, bool) {
	i := object.open + 1
	var last byte
	found := false
	for i < object.close {
		if i >= len(input) {
			return 0, false
		}
		c := input[i]
		if c == '"' {
			last, found = '"', true
			_, end, ok := parseJSONString(input, i)
			if !ok {
				return 0, false
			}
			i = end
			continue
		}
		if next, ok := skipComment(input, i); ok {
			i = next
			continue
		}
		if !isASCIISpace(c) {
			last, found = c, true
		}
		i++
	}
	return last, found
}

func byteAt(input string, idx int) (byte, bool) {
	if idx < 0 || idx >= len(input) {
		return 0, false
	}
	return input[idx], true
}

// isASCIISpace reports ASCII whitespace: space, \t, \n, \r and \f (not \v).
func isASCIISpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func stripJSONCComments(input string) string {
	var out strings.Builder
	out.Grow(len(input))
	inString := false
	for i := 0; i < len(input); i++ {
		c := input[i]
		if inString {
			out.WriteByte(c)
			if c == '\\' && i+1 < len(input) {
				i++
				out.WriteByte(input[i])
			} else if c == '"' {
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(input) && input[i+1] == '/':
			i += 2
			for i < len(input) && input[i] != '\n' {
				i++
			}
			if i < len(input) {
				out.WriteByte('\n')
			}
		case c == '/' && i+1 < len(input) && input[i+1] == '*':
			i += 2
			for i < len(input) && !(input[i] == '*' && i+1 < len(input) && input[i+1] == '/') {
				i++
			}
			i++ // on the '/' of "*/" (or past the end)
		default:
			out.WriteByte(c)
		}
	}
	return out.String()
}

func stripTrailingCommas(input string) string {
	runes := []rune(input)
	var out strings.Builder
	out.Grow(len(input))
	inString := false
	for i := 0; i < len(runes); i++ {
		ch := runes[i]
		if inString {
			out.WriteRune(ch)
			if ch == '\\' && i+1 < len(runes) {
				i++
				out.WriteRune(runes[i])
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			out.WriteRune(ch)
			continue
		}
		if ch == ',' {
			j := i + 1
			for j < len(runes) && unicode.IsSpace(runes[j]) {
				j++
			}
			if j < len(runes) && (runes[j] == '}' || runes[j] == ']') {
				continue
			}
		}
		out.WriteRune(ch)
	}
	return out.String()
}

// removeJSONCObjectProperty removes containerKey.serverKey by source span so
// comments elsewhere survive. containerKey may be a dot path ("mcp.servers").
// ok is false when the property does not exist.
func removeJSONCObjectProperty(input, containerKey, serverKey string) (out string, ok bool, err error) {
	if strings.TrimSpace(input) == "" {
		return "", false, nil
	}
	if err := validateJSONC(input, "input config"); err != nil {
		return "", false, err
	}
	object, found := findRootObject(input)
	if !found {
		return "", false, errors.New("Config root must be an object")
	}
	for _, segment := range strings.Split(containerKey, ".") {
		container, found := findProperty(input, object.open+1, object.close, segment)
		if !found {
			return "", false, nil
		}
		span, found := findValueSpan(input, container.valueStart)
		if !found {
			return "", false, fmt.Errorf("Could not locate %s value", segment)
		}
		if b, _ := byteAt(input, span.start); b != '{' {
			return "", false, nil
		}
		object = objectSpan{open: span.start, close: span.end - 1}
	}
	property, found := findProperty(input, object.open+1, object.close, serverKey)
	if !found {
		return "", false, nil
	}

	start := property.keyStart
	for start > 0 && isASCIISpace(input[start-1]) {
		start--
	}
	after := skipWSComments(input, property.valueEnd)
	end := property.valueEnd
	if b, _ := byteAt(input, after); b == ',' {
		end = after + 1
	} else if start > 0 && input[start-1] == ',' {
		start--
	}
	out = input[:start] + input[end:]
	if err := validateJSONC(out, "updated config"); err != nil {
		return "", false, err
	}
	return out, true, nil
}
