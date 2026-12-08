package agentbrowser

// TOML configs (Codex, Grok) are edited in place: the agent-browser table is
// cut out or spliced in and every other byte of the file stays as written.
// go-toml's syntax parser gives the line ranges. The output matches the
// toml_edit library that earlier Jean versions used (testdata/toml goldens),
// so the comments below name toml_edit's rules.

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/coollabsio/jean/internal/platform"
	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// tomlEntry is one key-value or table-header line of a TOML document.
type tomlEntry struct {
	header bool     // [table] or [[array table]]
	array  bool     // [[array table]]
	table  []string // the table the line opens (header) or belongs to (key-value)
	key    []string // dotted key of a key-value line
	name   string   // header: the text between its brackets, as written
	start  int      // start of the comments and blank lines before the line
	end    int      // end of the line, after its newline
}

func (e tomlEntry) path() []string { return slices.Concat(e.table, e.key) }

func hasPathPrefix(path, prefix []string) bool {
	return len(path) >= len(prefix) && slices.Equal(path[:len(prefix)], prefix)
}

// scanTOML lists the document's lines in file order. Comment lines are not
// entries: like toml_edit, they belong to the line after them.
func scanTOML(content []byte) ([]tomlEntry, error) {
	p := unstable.Parser{KeepComments: true}
	p.Reset(content)
	var entries []tomlEntry
	var table []string
	prevEnd := 0
	for p.NextExpression() {
		expr := p.Expression()
		if expr.Kind == unstable.Comment {
			continue
		}
		keys, keyStart, keyEnd := keyParts(expr)
		e := tomlEntry{start: prevEnd}
		var last int
		if expr.Kind == unstable.KeyValue {
			e.table, e.key = table, keys
			last = int(expr.Raw.Offset + expr.Raw.Length)
		} else {
			e.header, e.array = true, expr.Kind == unstable.ArrayTable
			e.table, table = keys, keys
			open := bytes.LastIndexByte(content[:keyStart], '[') + 1
			e.name = string(content[open : bytes.IndexByte(content[keyEnd:], ']')+keyEnd])
			last = keyEnd
		}
		e.end = lineEnd(content, last)
		entries = append(entries, e)
		prevEnd = e.end
	}
	return entries, p.Error()
}

// keyParts returns the parts of a dotted key and the byte range it spans.
func keyParts(expr *unstable.Node) (keys []string, start, end int) {
	for it := expr.Key(); it.Next(); {
		n := it.Node()
		if keys == nil {
			start = int(n.Raw.Offset)
		}
		keys = append(keys, string(n.Data))
		end = int(n.Raw.Offset + n.Raw.Length)
	}
	return keys, start, end
}

// lineEnd is the offset after the newline that ends the line holding from.
func lineEnd(content []byte, from int) int {
	if i := bytes.IndexByte(content[from:], '\n'); i >= 0 {
		return from + i + 1
	}
	return len(content)
}

// tomlNode is a table in toml_edit's tree: children in creation order, and
// the position (header entry index) toml_edit sorts tables by when it prints.
type tomlNode struct {
	name     string
	pos      int // -1: no header (implicit, dotted, or the root)
	children []*tomlNode
	elems    []*tomlNode // elements of an array of tables
}

func (n *tomlNode) child(name string) *tomlNode {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	c := &tomlNode{name: name, pos: -1}
	n.children = append(n.children, c)
	return c
}

func buildTOMLTree(entries []tomlEntry) *tomlNode {
	root := &tomlNode{pos: -1}
	current := root
	for i, e := range entries {
		n := root
		parts := e.key
		if e.header {
			parts = e.table
		} else {
			n = current
		}
		for j, name := range parts {
			c := n.child(name)
			switch {
			case e.header && j == len(parts)-1 && e.array:
				el := &tomlNode{name: name, pos: i}
				c.elems = append(c.elems, el)
				c = el
			case e.header && j == len(parts)-1:
				c.pos = i
			case len(c.elems) > 0:
				c = c.elems[len(c.elems)-1]
			}
			n = c
		}
		if e.header {
			current = n
		}
	}
	return root
}

// anchor is the position toml_edit gives a new table stored as child slot of
// the table at parent (nil parent: appended to the root): the position of the
// last table with a header it visits before the slot, depth first. The new
// table prints right after that table. -1 means after the root key-values.
func anchor(root *tomlNode, parent []string, slot string) int {
	last, done := -1, false
	var walk func(n *tomlNode, path []string)
	walk = func(n *tomlNode, path []string) {
		if n.pos >= 0 {
			last = n.pos
		}
		isParent := parent != nil && slices.Equal(path, parent)
		for _, c := range n.children {
			if isParent && c.name == slot {
				done = true
				return
			}
			childPath := append(slices.Clone(path), c.name)
			if len(c.elems) == 0 {
				walk(c, childPath)
			}
			for _, el := range c.elems {
				walk(el, childPath)
			}
			if done {
				return
			}
		}
		done = done || isParent
	}
	walk(root, []string{})
	return last
}

type tomlEdit struct {
	start, end int
	text       string
}

// applyEdits replaces each [start, end) range. Ranges must not overlap.
func applyEdits(content []byte, edits []tomlEdit) []byte {
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start < edits[j].start
		}
		return edits[i].end < edits[j].end
	})
	var out []byte
	cursor := 0
	for _, e := range edits {
		out = append(out, content[cursor:e.start]...)
		out = append(out, e.text...)
		cursor = e.end
	}
	return append(out, content[cursor:]...)
}

var serverPath = []string{"mcp_servers", MCPServerName}

// removalEdits cuts every line of the agent-browser server: its table, its
// subtables, and dotted keys under it.
func removalEdits(entries []tomlEntry) (edits []tomlEdit, removed []bool) {
	removed = make([]bool, len(entries))
	for i, e := range entries {
		if hasPathPrefix(e.path(), serverPath) {
			removed[i] = true
			edits = append(edits, tomlEdit{start: e.start, end: e.end})
		}
	}
	return edits, removed
}

// isInlineServers reports a root `mcp_servers = { ... }` line, which cannot
// hold a [mcp_servers.agent-browser] table.
func isInlineServers(entries []tomlEntry) bool {
	return slices.ContainsFunc(entries, func(e tomlEntry) bool {
		return !e.header && slices.Equal(e.path(), []string{"mcp_servers"})
	})
}

// tomlString quotes s the way toml_edit does by default: a literal string
// when s holds a backslash (Windows paths) and can be one, else a basic string.
func tomlString(s string) string {
	literalOK := !strings.ContainsFunc(s, func(r rune) bool { return r == '\'' || r == 0x7f || (r < 0x20 && r != '\t') })
	if strings.Contains(s, `\`) && literalOK {
		return "'" + s + "'"
	}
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
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// tomlTableBody renders the agent-browser server table as toml_edit prints it.
func (e mcpEntry) tomlTableBody() string {
	env := make([]string, 0, 3)
	for _, v := range e.env() {
		env = append(env, v.key+" = "+tomlString(v.value))
	}
	return "command = " + tomlString(e.command) + "\nargs = [\"mcp\"]\nenv = { " + strings.Join(env, ", ") + " }\nenabled = true\n"
}

// upsertTOMLServer sets [mcp_servers.agent-browser] to entry.
func upsertTOMLServer(content []byte, entry mcpEntry) ([]byte, error) {
	var doc map[string]any
	if err := toml.Unmarshal(content, &doc); err != nil {
		return nil, err
	}
	entries, err := scanTOML(content)
	if err != nil {
		return nil, err
	}
	header := "[mcp_servers." + MCPServerName + "]\n"
	var parent []string
	switch doc["mcp_servers"].(type) {
	case nil:
		header = "[mcp_servers]\n\n" + header
	case map[string]any:
		if isInlineServers(entries) {
			return nil, errors.New("inline mcp_servers tables are not supported")
		}
		parent = []string{"mcp_servers"}
	default:
		return nil, errors.New("mcp_servers is not a table")
	}

	// toml_edit keeps the key of a table it replaces, quoting included.
	for _, e := range entries {
		if e.header && !e.array && slices.Equal(e.table, serverPath) {
			header = "[" + e.name + "]\n"
			break
		}
	}
	edits, removed := removalEdits(entries)
	at := anchor(buildTOMLTree(entries), parent, MCPServerName)
	offset, keptBefore := -1, false
	for i, e := range entries {
		if i > at && e.header && !removed[i] {
			offset = e.start
			break
		}
	}
	for i := len(entries) - 1; offset < 0 && i >= 0; i-- {
		if !removed[i] {
			offset = entries[i].end
		}
	}
	offset = max(offset, 0)
	for i, e := range entries {
		keptBefore = keptBefore || (!removed[i] && e.end <= offset)
	}

	text := header + entry.tomlTableBody()
	if keptBefore {
		text = "\n" + text // toml_edit's default blank line before a table
	}
	if offset > 0 && content[offset-1] != '\n' {
		text = "\n" + text
	}
	return applyEdits(content, append(edits, tomlEdit{start: offset, end: offset, text: text})), nil
}

// removeFromRootArray removes every value string from the root array key,
// keeping the rest of the array as written.
func removeFromRootArray(content []byte, key, value string) []byte {
	for {
		next, ok := removeFirstFromRootArray(content, key, value)
		if !ok {
			return content
		}
		content = next
	}
}

func removeFirstFromRootArray(content []byte, key, value string) ([]byte, bool) {
	p := unstable.Parser{KeepComments: true}
	p.Reset(content)
	for p.NextExpression() {
		expr := p.Expression()
		if expr.Kind == unstable.Table || expr.Kind == unstable.ArrayTable {
			return nil, false
		}
		if expr.Kind != unstable.KeyValue {
			continue
		}
		keys, _, keyEnd := keyParts(expr)
		arr := expr.Value()
		if !slices.Equal(keys, []string{key}) || arr.Kind != unstable.Array {
			continue
		}
		var elems []*unstable.Node
		for it := arr.Children(); it.Next(); {
			n := it.Node()
			if n.Kind == unstable.Comment {
				continue
			}
			if n.Raw.Length == 0 {
				return nil, false // a nested array or table: leave it alone
			}
			elems = append(elems, n)
		}
		idx := slices.IndexFunc(elems, func(n *unstable.Node) bool {
			return n.Kind == unstable.String && string(n.Data) == value
		})
		if idx < 0 {
			return nil, false
		}
		open := bytes.IndexByte(content[keyEnd:], '[') + keyEnd
		endOf := func(n *unstable.Node) int { return int(n.Raw.Offset + n.Raw.Length) }
		commas := make([]int, len(elems)-1)
		for j := range commas {
			commas[j] = scanArray(content, endOf(elems[j]), ',')
		}
		last := endOf(elems[len(elems)-1])
		closing := scanArray(content, last, ']')
		trailing := scanArray(content, last, ',')
		if trailing > closing {
			trailing = -1
		}
		start := func(j int) int {
			if j == 0 {
				return open + 1
			}
			return commas[j-1] + 1
		}
		var cut tomlEdit
		switch n := len(elems); {
		case n == 1 && trailing >= 0:
			cut = tomlEdit{start: open + 1, end: trailing + 1}
		case n == 1:
			cut = tomlEdit{start: open + 1, end: closing}
		case idx < n-1:
			cut = tomlEdit{start: start(idx), end: commas[idx] + 1}
		case trailing >= 0:
			cut = tomlEdit{start: commas[idx-1], end: trailing}
		default:
			cut = tomlEdit{start: commas[idx-1], end: closing}
		}
		return applyEdits(content, []tomlEdit{cut}), true
	}
	return nil, false
}

// scanArray finds the next want byte at or after from, skipping comments.
// Between array values only whitespace, comments and separators occur.
func scanArray(content []byte, from int, want byte) int {
	for i := from; i < len(content); i++ {
		switch content[i] {
		case want:
			return i
		case '#':
			i = lineEnd(content, i) - 1
		case ']':
			return len(content)
		}
	}
	return len(content)
}

func readTOMLMap(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func installTOMLServer(path string, entry mcpEntry, label string, clearDisabledList bool) (written, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return written{}, fmt.Errorf("Failed to create %s: %v", filepath.Dir(path), err)
	}
	content, err := readOptional(path)
	if err != nil {
		return written{}, err
	}
	if strings.TrimSpace(content) == "" {
		content = "" // toml_edit starts a new document
	}
	content = strings.ReplaceAll(content, "\r\n", "\n") // toml_edit writes LF line endings
	updated, err := upsertTOMLServer([]byte(content), entry)
	if err != nil {
		return written{}, fmt.Errorf("Failed to parse %s TOML %s: %v", label, path, err)
	}
	if clearDisabledList {
		updated = removeFromRootArray(updated, "disabled_mcp_servers", MCPServerName)
	}
	var check map[string]any
	if err := toml.Unmarshal(updated, &check); err != nil {
		return written{}, fmt.Errorf("Generated invalid %s TOML: %v", label, err)
	}
	backup, err := platform.WriteFileAtomicallyWithBackup(path, updated)
	if err != nil {
		return written{}, err
	}
	return written{path, backup}, nil
}

// removeTOMLServer removes the Jean-written entry. ok is false when the file
// has none.
func removeTOMLServer(path string) (written, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return written{}, false, nil
	}
	if err != nil {
		return written{}, false, fmt.Errorf("Failed to read %s: %v", path, err)
	}
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return written{}, false, fmt.Errorf("Failed to parse %s: %v", path, err)
	}
	servers, _ := doc["mcp_servers"].(map[string]any)
	server, _ := servers[MCPServerName].(map[string]any)
	if !isJeanEnv(server["env"]) {
		return written{}, false, nil
	}
	entries, err := scanTOML(data)
	if err != nil {
		return written{}, false, fmt.Errorf("Failed to parse %s: %v", path, err)
	}
	edits, _ := removalEdits(entries)
	if len(edits) == 0 {
		return written{}, false, fmt.Errorf("Failed to update %s: inline mcp_servers tables are not supported", path)
	}
	updated := bytes.ReplaceAll(applyEdits(data, edits), []byte("\r\n"), []byte("\n"))
	backup, err := platform.WriteFileAtomicallyWithBackup(path, updated)
	if err != nil {
		return written{}, false, err
	}
	return written{path, backup}, true, nil
}
