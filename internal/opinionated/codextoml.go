package opinionated

import (
	"bytes"
	"slices"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// tomlItem is one top-level TOML expression (a table header or a key-value)
// and the bytes toml_edit attributes to it: the blank and comment lines
// before it (its decor prefix), its own lines, and its trailing comment.
type tomlItem struct {
	header     bool     // [table] or [[array table]]
	path       []string // full dotted path: table path + key path
	start, end int      // byte range in the document
}

// scanTOML splits a TOML document into its top-level items.
func scanTOML(content []byte) ([]tomlItem, error) {
	var check map[string]any
	if err := toml.Unmarshal(content, &check); err != nil {
		return nil, err
	}
	p := unstable.Parser{}
	p.Reset(content)
	var items []tomlItem
	var table []string
	prevEnd := 0
	for p.NextExpression() {
		expr := p.Expression()
		if expr.Kind != unstable.Table && expr.Kind != unstable.ArrayTable && expr.Kind != unstable.KeyValue {
			continue
		}
		var keyPath []string
		contentEnd := 0
		for it := expr.Key(); it.Next(); {
			node := it.Node()
			keyPath = append(keyPath, string(node.Data))
			contentEnd = int(node.Raw.Offset + node.Raw.Length)
		}
		item := tomlItem{start: prevEnd}
		if expr.Kind == unstable.KeyValue {
			item.path = append(slices.Clone(table), keyPath...)
			contentEnd = int(expr.Raw.Offset + expr.Raw.Length)
		} else {
			item.header = true
			table = keyPath
			item.path = keyPath
		}
		item.end = lineEnd(content, contentEnd)
		prevEnd = item.end
		items = append(items, item)
	}
	if err := p.Error(); err != nil {
		return nil, err
	}
	return items, nil
}

// lineEnd is the offset just past the newline that ends the line holding offset.
func lineEnd(content []byte, offset int) int {
	if nl := bytes.IndexByte(content[offset:], '\n'); nl >= 0 {
		return offset + nl + 1
	}
	return len(content)
}

// isEntry reports whether path lies in table.key (the entry itself or
// anything below it).
func isEntry(path []string, table, key string) bool {
	return len(path) >= 2 && path[0] == table && path[1] == key
}

// tomlHasTableEntry mirrors toml_edit doc[table].as_table().get(key): an
// inline table (table = { ... }) does not count.
func tomlHasTableEntry(content []byte, table, key string) (bool, error) {
	items, err := scanTOML(content)
	if err != nil {
		return false, err
	}
	for _, item := range items {
		if isEntry(item.path, table, key) {
			return true, nil
		}
	}
	return false, nil
}

// tomlRemoveTableEntry removes table.key the way toml_edit's
// doc[table].as_table_mut().remove(key) does: its headers, key-values and
// their decor go, every other byte stays.
func tomlRemoveTableEntry(content []byte, table, key string) ([]byte, bool, error) {
	items, err := scanTOML(content)
	if err != nil {
		return nil, false, err
	}
	var out []byte
	removing := false // inside a removed [table.key...] section
	kept := 0
	changed := false
	for _, item := range items {
		if item.header {
			removing = isEntry(item.path, table, key)
		}
		if removing || isEntry(item.path, table, key) {
			out = append(out, content[kept:item.start]...)
			kept = item.end
			changed = true
		}
	}
	if !changed {
		return content, false, nil
	}
	return append(out, content[kept:]...), true, nil
}
