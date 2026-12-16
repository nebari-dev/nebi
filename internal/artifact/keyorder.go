package artifact

import (
	"fmt"

	"github.com/pelletier/go-toml/v2/unstable"
)

// dependencyEntry names one entry of a top-level dependency table: the
// table's key (dependencies or pypi-dependencies) and the entry's key, as
// the decoded document has them.
type dependencyEntry struct {
	table, name string
}

// dependencyOrder returns, for each entry of the top-level dependency
// tables (dependencyTables), its place in the order the entries' keys
// first appear in content: 0 for the first, then 1, and so on across both
// tables. go-toml decodes tables into maps, which have no order, so the
// order is read from the document with go-toml's own parser.
//
// An entry appears where the first key that names it appears, whichever
// form that key takes:
//
//   - a key under the table's header: numpy = "1" under [dependencies];
//   - a dotted key: numpy.version = "1" under [dependencies], or
//     dependencies.numpy = "1" before any table header;
//   - a key of an inline table: dependencies = { numpy = "1" };
//   - a sub-table header: [dependencies.numpy].
//
// An entry named again later, such as by [dependencies.numpy] after
// numpy.version = "1", keeps its first place. Keys are compared as decoded,
// so "numpy" and numpy are the same key. Only the top-level tables are
// read: [feature.<name>.dependencies], [target.<platform>.dependencies] and
// the like are not part of Manifest.Dependencies.
//
// content must be a document decodeManifest accepted, so it parses and is
// no deeper than MaxManifestNesting; the error is the parser's otherwise.
func dependencyOrder(content string) (map[dependencyEntry]int, error) {
	order := map[dependencyEntry]int{}
	note := func(path []string) {
		if len(path) < 2 || !isDependencyTable(path[0]) {
			return
		}
		e := dependencyEntry{table: path[0], name: path[1]}
		if _, seen := order[e]; !seen {
			order[e] = len(order)
		}
	}

	var p unstable.Parser
	p.Reset([]byte(content))
	var table []string // the path of the last table header
	for p.NextExpression() {
		expr := p.Expression()
		switch expr.Kind {
		case unstable.Table, unstable.ArrayTable:
			table = keyPath(nil, expr.Key())
			note(table)
		case unstable.KeyValue:
			noteKeyValue(table, expr, note)
		}
	}
	if err := p.Error(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return order, nil
}

// noteKeyValue calls note with the full path of the key of kv, a key/value
// expression under the table at prefix, and, while that path names a
// dependency table rather than an entry of one, with the paths of the keys
// of an inline table it holds.
func noteKeyValue(prefix []string, kv *unstable.Node, note func([]string)) {
	path := keyPath(prefix, kv.Key())
	note(path)
	value := kv.Value()
	if len(path) != 1 || !isDependencyTable(path[0]) || value.Kind != unstable.InlineTable {
		return
	}
	entries := value.Children()
	for entries.Next() {
		if entry := entries.Node(); entry.Kind == unstable.KeyValue {
			noteKeyValue(path, entry, note)
		}
	}
}

// keyPath returns prefix followed by the parts of a dotted key, decoded.
// It does not change prefix.
func keyPath(prefix []string, key unstable.Iterator) []string {
	path := append([]string{}, prefix...)
	for key.Next() {
		path = append(path, string(key.Node().Data))
	}
	return path
}

// isDependencyTable reports whether key is the key of one of
// dependencyTables.
func isDependencyTable(key string) bool {
	for _, t := range dependencyTables {
		if t.key == key {
			return true
		}
	}
	return false
}
