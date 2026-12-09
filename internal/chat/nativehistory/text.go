package nativehistory

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ---- JSON: a missing key, a wrong type, or a non-object all read as
// absent.

// decodeJSON decodes one JSON value: numbers stay exact and
// trailing data is an error.
func decodeJSON(data string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(data))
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

func parseJSON(line string) (any, bool) {
	v, err := decodeJSON(line)
	return v, err == nil
}

// readJSONFile reads a UTF-8 file and decodes it as one JSON value.
func readJSONFile(path string) (any, bool) {
	data, ok := readUTF8(path)
	if !ok {
		return nil, false
	}
	return parseJSON(data)
}

// field reads key: present (JSON null included) only on an object.
func field(v any, key string) (any, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	value, ok := obj[key]
	return value, ok
}

func get(v any, key string) any {
	value, _ := field(v, key)
	return value
}

// firstPresent is get(a).or_else(|| get(b)): the first key present, whatever
// its value.
func firstPresent(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		if value, ok := field(v, key); ok {
			return value, true
		}
	}
	return nil, false
}

func strField(v any, key string) (string, bool) {
	s, ok := get(v, key).(string)
	return s, ok
}

func optStr(v any, key string) *string {
	if s, ok := strField(v, key); ok {
		return &s
	}
	return nil
}

func isStr(v any, key, want string) bool {
	s, ok := strField(v, key)
	return ok && s == want
}

func boolField(v any, key string) (bool, bool) {
	b, ok := get(v, key).(bool)
	return b, ok
}

func isTrue(v any, key string) bool {
	b, ok := boolField(v, key)
	return ok && b
}

// u64Value reads a non-negative integer that fits in 64 bits.
func u64Value(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

// ---- Files

// readUTF8 reads a file as text: it fails on invalid UTF-8.
func readUTF8(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(data) {
		return "", false
	}
	return string(data), true
}

// readLines returns the first max lines of a UTF-8 file.
// It reads only those lines: rollouts and transcripts can be hundreds of MB.
func readLines(path string, max int) ([]string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	r := bufio.NewReader(f)
	var lines []string
	for len(lines) < max {
		line, err := r.ReadString('\n')
		if !utf8.ValidString(line) {
			return nil, false
		}
		if line != "" {
			lines = append(lines, strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, false
		}
	}
	return lines, true
}

// lineReader reads lines without a length limit: it stops at the end
// of the file, a read error, or a line that is not UTF-8.
type lineReader struct{ r *bufio.Reader }

func newLineReader(r io.Reader) lineReader { return lineReader{bufio.NewReader(r)} }

func (l lineReader) next() (string, bool) {
	line, err := l.r.ReadBytes('\n')
	if len(line) == 0 || (err != nil && err != io.EOF) || !utf8.Valid(line) {
		return "", false
	}
	return string(bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))), true
}

// splitExt splits a file name into stem and extension: a leading dot starts
// no extension.
func splitExt(name string) (stem, ext string, ok bool) {
	i := strings.LastIndexByte(name, '.')
	if name == ".." || i <= 0 {
		return name, "", false
	}
	return name[:i], name[i+1:], true
}

// homeDir is the user's home directory.
func homeDir() (string, bool) {
	home, err := os.UserHomeDir()
	return home, err == nil && home != ""
}

// ---- Paths

// worktree is the worktree path a request names, with its comparison key
// computed once per scan.
type worktree struct {
	path string
	key  string
}

func newWorktree(path string) worktree { return worktree{path: path, key: pathKey(path)} }

// matches reports whether cwd is the worktree's path.
func (w worktree) matches(cwd string) bool { return pathKey(cwd) == w.key }

// pathKey is the key paths compare by: the canonical path when it exists,
// else the path as given, equal when their components are (so a trailing
// slash, a doubled separator, or an inner "." do not count, but ".." does).
func pathKey(path string) string {
	if path != "" {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			if abs, err := filepath.Abs(resolved); err == nil {
				path = abs
			}
		}
	}
	volume := filepath.VolumeName(path)
	rest := path[len(volume):]
	rooted := rest != "" && os.IsPathSeparator(rest[0])
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r < utf8.RuneSelf && os.IsPathSeparator(byte(r)) })
	kept := parts[:0]
	for i, part := range parts {
		// Keep "." only as the first component of a relative path.
		if part != "." || (i == 0 && !rooted) {
			kept = append(kept, part)
		}
	}
	key := volume
	if rooted {
		key += string(filepath.Separator)
	}
	return key + strings.Join(kept, string(filepath.Separator))
}

// ---- Titles

// Context Codex and Claude inject as the first user message; never a title.
var (
	codexContextPrefixes = []string{
		"# AGENTS.md instructions for ",
		"# CLAUDE.md instructions for ",
		"<environment_context>",
		"<permissions instructions>",
		"<turn_aborted>",
		"<user_editable_context>",
	}
	nativeContextPrefixes = slices.Concat(codexContextPrefixes, []string{"<local-command-caveat>"})
)

func hasContextPrefix(text string, prefixes []string) bool {
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	for _, prefix := range prefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

func trimUserTitle(text string, contextPrefixes []string) (string, bool) {
	if hasContextPrefix(text, contextPrefixes) {
		return "", false
	}
	return trimTitle(text)
}

// titleFromContent reads a message's content: a string, or the first text
// item that trim accepts.
func titleFromContent(content any, trim func(string) (string, bool)) (string, bool) {
	switch c := content.(type) {
	case string:
		return trim(c)
	case []any:
		return titleFromItems(c, "text", trim)
	}
	return "", false
}

// titleFromItems returns the first item of itemType whose text trim accepts.
// An item of that type without a text string ends the search.
func titleFromItems(items []any, itemType string, trim func(string) (string, bool)) (string, bool) {
	for _, item := range items {
		if !isStr(item, "type", itemType) {
			continue
		}
		text, ok := strField(item, "text")
		if !ok {
			return "", false
		}
		if title, ok := trim(text); ok {
			return title, true
		}
	}
	return "", false
}

// trimTitle collapses whitespace to single spaces and cuts the title to 96
// characters; empty text is no title.
func trimTitle(text string) (string, bool) {
	oneLine := strings.Join(strings.Fields(text), " ")
	if oneLine == "" {
		return "", false
	}
	if utf8.RuneCountInString(oneLine) > 96 {
		return string([]rune(oneLine)[:93]) + "…", true
	}
	return oneLine, true
}

// humanizeSlug turns "happy-purple-cat" into "Happy Purple Cat".
func humanizeSlug(slug string) string {
	var words []string
	for _, part := range strings.Split(slug, "-") {
		if part == "" {
			continue
		}
		r, size := utf8.DecodeRuneInString(part)
		words = append(words, strings.ToUpper(string(r))+part[size:])
	}
	return strings.Join(words, " ")
}

// stripWrappingTag removes <tag>…</tag> around the whole text.
func stripWrappingTag(text, tag string) string {
	trimmed := strings.TrimSpace(text)
	if inner, ok := strings.CutPrefix(trimmed, "<"+tag+">"); ok {
		if inner, ok := strings.CutSuffix(inner, "</"+tag+">"); ok {
			trimmed = inner
		}
	}
	return strings.TrimSpace(trimmed)
}

// truncateBytes keeps at most n bytes, cut back to a character boundary.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
