package jeanmcp

// Rust edits Codex and Grok config.toml with toml_edit, which keeps comments
// and order outside the table it changes. go-toml/v2 re-encodes the whole
// file, so this file edits the text instead: it replaces, appends or deletes
// the `[<key>.<name>]` table block (with its subtables) and filters a name out
// of the top-level `disabled_mcp_servers` array.
//
// Every edit is checked: the edited text must decode to exactly the document
// the change describes. When it does not (a layout the text editor does not
// handle, such as an inline `mcp_servers = { ... }` table or dotted keys), the
// expected document is re-encoded with go-toml instead. That keeps the data
// right and loses comments only in those rare layouts.

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

// tomlParseError says whether the input or the generated output failed to parse.
type tomlParseError struct {
	source string // "input" or "output"
	err    error
}

func (e *tomlParseError) Error() string { return e.err.Error() }

func parseTOML(src string) (map[string]any, error) {
	doc := map[string]any{}
	if err := toml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// editTOML applies change to the decoded document and textEdit to the text.
// It returns the edited text when it decodes to the changed document, or the
// changed document re-encoded otherwise. change may return an error (for
// example a missing server) to abort the edit.
func editTOML(src string, change func(doc map[string]any) error, textEdit func(src string) string) (string, error) {
	expected, err := parseTOML(src)
	if err != nil {
		return "", &tomlParseError{source: "input", err: err}
	}
	if err := change(expected); err != nil {
		return "", err
	}
	edited := textEdit(src)
	if got, err := parseTOML(edited); err == nil && reflect.DeepEqual(got, expected) {
		return edited, nil
	}
	log.Printf("jeanmcp: TOML text edit did not match the expected document; re-encoding the whole file")
	data, err := toml.Marshal(expected)
	if err != nil {
		return "", &tomlParseError{source: "output", err: err}
	}
	if _, err := parseTOML(string(data)); err != nil {
		return "", &tomlParseError{source: "output", err: err}
	}
	return string(data), nil
}

// setTOMLTable sets <key>.<name> to the table rendered as block (whose
// decoded form is value), creating <key> when missing. With clearDisabled it
// also removes name from the top-level `disabled_mcp_servers` array.
func setTOMLTable(src, key, name, block string, value map[string]any, clearDisabled bool) (string, error) {
	created := false
	return editTOML(src, func(doc map[string]any) error {
		container, ok := doc[key].(map[string]any)
		if !ok {
			if _, exists := doc[key]; exists {
				return fmt.Errorf("%s must be a table", key)
			}
			container = map[string]any{}
			doc[key] = container
			created = true
		}
		container[name] = value
		if clearDisabled {
			removeDisabledValue(doc, name)
		}
		return nil
	}, func(src string) string {
		if created {
			block = containerHeader(key) + block
		}
		out := replaceTOMLTable(src, key, name, block)
		if clearDisabled {
			out = removeFromDisabledText(out, name)
		}
		return out
	})
}

// removeTOMLTable deletes <key>.<name> and drops name from
// `disabled_mcp_servers`. found is false when the table does not exist.
func removeTOMLTable(src, key, name string) (out string, found bool, err error) {
	out, err = editTOML(src, func(doc map[string]any) error {
		container, ok := doc[key].(map[string]any)
		if !ok {
			return errNotFound
		}
		if _, ok := container[name]; !ok {
			return errNotFound
		}
		delete(container, name)
		removeDisabledValue(doc, name)
		return nil
	}, func(src string) string {
		return removeFromDisabledText(deleteTOMLTable(src, key, name), name)
	})
	if errors.Is(err, errNotFound) {
		return "", false, nil
	}
	return out, err == nil, err
}

var errNotFound = errors.New("not found")

func removeDisabledValue(doc map[string]any, name string) {
	list, ok := doc["disabled_mcp_servers"].([]any)
	if !ok {
		return
	}
	kept := []any{}
	for _, v := range list {
		if s, ok := v.(string); ok && s == name {
			continue
		}
		kept = append(kept, v)
	}
	doc["disabled_mcp_servers"] = kept
}

// --- Line scanner ---

type tomlLineKind int

const (
	tomlBlank tomlLineKind = iota
	tomlComment
	tomlContent
	tomlHeader
)

type tomlLine struct {
	kind   tomlLineKind
	header []string // key path of a table header line
}

// scanTOMLLines classifies each line of lines. It tracks multi-line strings
// and open arrays, so a line inside either is never taken for a header.
func scanTOMLLines(lines []string) []tomlLine {
	out := make([]tomlLine, len(lines))
	var inML string // "" or the open multi-line delimiter
	depth := 0
	for n, text := range lines {
		if inML == "" && depth == 0 {
			trimmed := strings.TrimLeft(strings.TrimRight(text, "\r"), " \t")
			switch {
			case trimmed == "":
				out[n] = tomlLine{kind: tomlBlank}
				continue
			case trimmed[0] == '#':
				out[n] = tomlLine{kind: tomlComment}
				continue
			case trimmed[0] == '[':
				if path, ok := parseTOMLHeader(trimmed); ok {
					out[n] = tomlLine{kind: tomlHeader, header: path}
					continue
				}
			}
		}
		out[n] = tomlLine{kind: tomlContent}
		inML, depth = scanTOMLText(text, inML, depth)
	}
	return out
}

// scanTOMLText advances the multi-line string and bracket state over one line.
func scanTOMLText(text, inML string, depth int) (string, int) {
	i := 0
	for i < len(text) {
		if inML != "" {
			if inML == `"""` && text[i] == '\\' {
				i += 2
				continue
			}
			if strings.HasPrefix(text[i:], inML) {
				i += 3
				// Up to two quotes may sit right before the closing delimiter.
				for extra := 0; extra < 2 && i < len(text) && text[i] == inML[0]; extra++ {
					i++
				}
				inML = ""
				continue
			}
			i++
			continue
		}
		switch c := text[i]; c {
		case '#':
			return inML, depth
		case '"', '\'':
			delim := strings.Repeat(string(c), 3)
			if strings.HasPrefix(text[i:], delim) {
				inML = delim
				i += 3
				continue
			}
			i = skipTOMLString(text, i)
			continue
		case '[', '{':
			depth++
		case ']', '}':
			if depth > 0 {
				depth--
			}
		}
		i++
	}
	return inML, depth
}

// skipTOMLString returns the index after the single-line string at i.
func skipTOMLString(text string, i int) int {
	quote := text[i]
	i++
	for i < len(text) {
		if quote == '"' && text[i] == '\\' {
			i += 2
			continue
		}
		if text[i] == quote {
			return i + 1
		}
		i++
	}
	return i
}

// parseTOMLHeader parses "[a.b]" or "[[a.b]]" with an optional trailing comment.
func parseTOMLHeader(line string) ([]string, bool) {
	array := strings.HasPrefix(line, "[[")
	i := 1
	if array {
		i = 2
	}
	path, i, ok := parseTOMLKeyPath(line, i)
	if !ok {
		return nil, false
	}
	closing := "]"
	if array {
		closing = "]]"
	}
	if !strings.HasPrefix(line[i:], closing) {
		return nil, false
	}
	rest := strings.TrimLeft(line[i+len(closing):], " \t\r")
	if rest != "" && rest[0] != '#' {
		return nil, false
	}
	return path, true
}

// parseTOMLKeyPath parses a dotted key starting at i, returning the index
// after it (whitespace skipped).
func parseTOMLKeyPath(s string, i int) ([]string, int, bool) {
	var path []string
	for {
		i = skipTOMLSpace(s, i)
		if i >= len(s) {
			return nil, 0, false
		}
		var part string
		switch s[i] {
		case '"', '\'':
			end := skipTOMLString(s, i)
			if end > len(s) || s[end-1] != s[i] || end-i < 2 {
				return nil, 0, false
			}
			decoded, ok := decodeTOMLString(s[i:end])
			if !ok {
				return nil, 0, false
			}
			part, i = decoded, end
		default:
			start := i
			for i < len(s) && isBareKeyByte(s[i]) {
				i++
			}
			if i == start {
				return nil, 0, false
			}
			part = s[start:i]
		}
		path = append(path, part)
		i = skipTOMLSpace(s, i)
		if i < len(s) && s[i] == '.' {
			i++
			continue
		}
		return path, i, true
	}
}

func decodeTOMLString(raw string) (string, bool) {
	var v struct{ V string }
	if toml.Unmarshal([]byte("V = "+raw), &v) != nil {
		return "", false
	}
	return v.V, true
}

func skipTOMLSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func isBareKeyByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

// --- Table edits ---

// tableRegions returns [from, to) line ranges of every `[key.name...]` block.
// A block ends at the next foreign header; trailing blank and comment lines
// stay outside it, because they lead the next table.
func tableRegions(lines []tomlLine, key, name string) [][2]int {
	ours := func(h []string) bool { return len(h) >= 2 && h[0] == key && h[1] == name }
	var regions [][2]int
	for i := 0; i < len(lines); {
		if lines[i].kind != tomlHeader || !ours(lines[i].header) {
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && !(lines[j].kind == tomlHeader && !ours(lines[j].header)) {
			j++
		}
		end := j
		for end > i+1 && (lines[end-1].kind == tomlBlank || lines[end-1].kind == tomlComment) {
			end--
		}
		regions = append(regions, [2]int{i, end})
		i = j
	}
	return regions
}

// replaceTOMLTable puts block in place of the first `[key.name]` block and
// drops the others, or appends block when there is none.
func replaceTOMLTable(src, key, name, block string) string {
	if strings.TrimSpace(src) == "" {
		return block
	}
	lines := strings.Split(src, "\n")
	regions := tableRegions(scanTOMLLines(lines), key, name)
	if len(regions) == 0 {
		if !strings.HasSuffix(src, "\n") {
			src += "\n"
		}
		return src + "\n" + block
	}
	blockLines := strings.Split(strings.TrimSuffix(block, "\n"), "\n")
	var out []string
	next := 0
	for n, r := range regions {
		out = append(out, lines[next:r[0]]...)
		if n == 0 {
			out = append(out, blockLines...)
		}
		next = r[1]
	}
	out = append(out, lines[next:]...)
	return strings.Join(out, "\n")
}

// deleteTOMLTable removes every `[key.name...]` block and the blank lines after it.
func deleteTOMLTable(src, key, name string) string {
	lines := strings.Split(src, "\n")
	scanned := scanTOMLLines(lines)
	regions := tableRegions(scanned, key, name)
	if len(regions) == 0 {
		return src
	}
	var out []string
	next := 0
	for _, r := range regions {
		out = append(out, lines[next:r[0]]...)
		next = r[1]
		for next < len(lines)-1 && scanned[next].kind == tomlBlank {
			next++
		}
	}
	rest := lines[next:]
	if allBlank(scanned[next:]) {
		// The removed block ended the file: drop the blank lines that led it.
		for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
			out = out[:len(out)-1]
		}
		rest = []string{""}
		if len(out) == 0 {
			return ""
		}
	}
	out = append(out, rest...)
	return strings.Join(out, "\n")
}

func allBlank(lines []tomlLine) bool {
	for _, l := range lines {
		if l.kind != tomlBlank {
			return false
		}
	}
	return true
}

// removeFromDisabledText drops string elements equal to name from the
// top-level `disabled_mcp_servers = [...]` array. Other elements keep their
// text; the array is rewritten on one line only when something was removed.
func removeFromDisabledText(src, name string) string {
	lines := strings.Split(src, "\n")
	scanned := scanTOMLLines(lines)
	offset := 0
	for n, line := range lines {
		if scanned[n].kind == tomlHeader {
			return src
		}
		if scanned[n].kind == tomlContent {
			if out, ok := rewriteDisabledArray(src, offset, name); ok {
				return out
			}
		}
		offset += len(line) + 1
	}
	return src
}

func rewriteDisabledArray(src string, lineStart int, name string) (string, bool) {
	path, i, ok := parseTOMLKeyPath(src, lineStart)
	if !ok || len(path) != 1 || path[0] != "disabled_mcp_servers" || i >= len(src) || src[i] != '=' {
		return "", false
	}
	i = skipTOMLSpace(src, i+1)
	if i >= len(src) || src[i] != '[' {
		return "", false
	}
	open := i
	i++
	segments := []*arraySegment{{}}
	depth := 1
	for i < len(src) {
		cur := segments[len(segments)-1]
		c := src[i]
		switch {
		case c == '#':
			start := i
			for i < len(src) && src[i] != '\n' {
				i++
			}
			cur.raw.WriteString(src[start:i])
			continue
		case c == '"' || c == '\'':
			if strings.HasPrefix(src[i:], strings.Repeat(string(c), 3)) {
				return "", false // multi-line strings: leave to the fallback
			}
			end := skipTOMLString(src, i)
			cur.raw.WriteString(src[i:end])
			cur.clean.WriteString(src[i:end])
			i = end
			continue
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
			if depth == 0 {
				return removeDisabledSegments(src, open, i, segments, name)
			}
		case c == ',' && depth == 1:
			segments = append(segments, &arraySegment{})
			i++
			continue
		}
		cur.raw.WriteByte(c)
		if !isASCIISpace(c) {
			cur.clean.WriteByte(c)
		}
		i++
	}
	return "", false
}

// arraySegment is the text between two commas of an array: raw keeps
// whitespace and comments (toml_edit keeps each element's decor), clean is
// the bare value ("" for the trailing part after a trailing comma).
type arraySegment struct{ raw, clean strings.Builder }

// removeDisabledSegments rebuilds the array src[open:close+1] without the
// elements equal to name, keeping the other elements' text.
func removeDisabledSegments(src string, open, close int, segments []*arraySegment, name string) (string, bool) {
	var kept []string
	removed := false
	last := len(segments) - 1
	trailing := ""
	for n, seg := range segments {
		if n == last && seg.clean.Len() == 0 {
			trailing = seg.raw.String()
			break
		}
		if s, ok := decodeTOMLString(seg.clean.String()); ok && s == name {
			removed = true
			continue
		}
		kept = append(kept, seg.raw.String())
	}
	if !removed {
		return src, true
	}
	array := strings.Join(kept, ",")
	if len(kept) > 0 && segments[last].clean.Len() == 0 && last > 0 {
		array += ","
	}
	return src[:open] + "[" + array + trailing + "]" + src[close+1:], true
}

// --- Rendering ---

// containerHeader is the empty `[key]` table toml_edit writes before the first
// server when the container did not exist.
func containerHeader(key string) string { return "[" + tomlKey(key) + "]\n\n" }

// tomlKey renders a key bare when it can, quoted otherwise.
func tomlKey(k string) string {
	if k == "" {
		return `""`
	}
	for i := 0; i < len(k); i++ {
		if !isBareKeyByte(k[i]) {
			return tomlQuote(k)
		}
	}
	return k
}

// tomlQuote renders a string the way toml_edit does: a basic string, or a
// literal one ('...') when the value holds '"' or '\\' and a literal can hold it.
func tomlQuote(s string) string {
	if strings.ContainsAny(s, `"\`) && !strings.ContainsRune(s, '\'') && !hasControl(s) {
		return "'" + s + "'"
	}
	return tomlBasicString(s)
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\t' || r == 0x7f {
			return true
		}
	}
	return false
}

// tomlBasicString renders a TOML basic string.
func tomlBasicString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				b.WriteString(`\u00`)
				b.WriteByte("0123456789abcdef"[r>>4])
				b.WriteByte("0123456789abcdef"[r&0xf])
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
