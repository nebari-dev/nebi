package artifact

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// PackageKind says where a package comes from: a conda channel or a PyPI
// index. Requested packages (Requirement) and resolved packages
// (ResolvedPackage) use the same values.
type PackageKind string

const (
	KindConda PackageKind = "conda"
	KindPyPI  PackageKind = "pypi"
)

// Channel is one of the workspace channels. A channel table can set more
// than a Channel holds (exclude-newer): ParseManifest then names the
// channel list in UnreadTables.
type Channel struct {
	// Name is the channel as written: a name such as "conda-forge" or a
	// URL.
	Name string `json:"name"`
	// Priority is set when the channel is written as a table with a
	// priority, { channel = "bioconda", priority = 1 }.
	Priority *int64 `json:"priority,omitempty"`
}

// SourceKind is how a requested package that is not taken from a channel
// or an index by version is located.
type SourceKind string

const (
	SourcePath SourceKind = "path"
	SourceGit  SourceKind = "git"
	SourceURL  SourceKind = "url"
)

// Source is set on a requested package that names a local path, a git
// repository or a URL instead of (or as well as) a version: pixi.toml's
// path, git and url keys, with the git reference and the other keys that
// go with them.
type Source struct {
	Kind SourceKind `json:"kind"`
	// Location is the path, repository URL or URL, as written.
	Location     string `json:"location"`
	Branch       string `json:"branch,omitempty"`
	Tag          string `json:"tag,omitempty"`
	Rev          string `json:"rev,omitempty"`
	Subdirectory string `json:"subdirectory,omitempty"`
	// Editable is PyPI's editable = true, for a path.
	Editable bool `json:"editable,omitempty"`
}

// Requirement is one requested package of the default feature: an entry of
// the top-level [dependencies] (conda) or [pypi-dependencies] table.
type Requirement struct {
	// Name is the package name as written.
	Name string      `json:"name"`
	Kind PackageKind `json:"kind"`
	// Version is the version constraint as written, for example ">=2",
	// "3.12.*" or, for a conda package, a match spec such as "1.2 py*".
	// It is "*" when the entry gives no version and Source is nil, and
	// empty when the entry gives no version and Source is set: a package
	// from a path, a git repository or a URL has no version constraint
	// unless one is written.
	Version string `json:"version"`
	// Build and Channel are a conda package's build string and the
	// channel it must come from.
	Build   string `json:"build,omitempty"`
	Channel string `json:"channel,omitempty"`
	// Extras are the extras (optional dependencies) selected, in the order
	// written.
	Extras []string `json:"extras,omitempty"`
	// Index is the index a PyPI package must come from.
	Index  string  `json:"index,omitempty"`
	Source *Source `json:"source,omitempty"`
	// Other holds the keys of a table entry that have no field here (for
	// example build-number, subdir, md5 or sha256 of a conda package), as
	// key to value: a string as written, any other value in JSON.
	Other map[string]string `json:"other,omitempty"`
	// Spec is the entry on one line without its name, the form the CLI and
	// the requested-package diff show: the version (left out when it is
	// "*" or empty), then the source as path=, git= or url= with branch=,
	// tag=, rev=, subdirectory= and editable, then build=, channel=,
	// extras= (comma-separated), index= and the Other keys in sorted
	// order, separated by spaces. It is empty for a package of any
	// version with no other settings.
	Spec string `json:"spec"`
}

// requirementKey names a requested package for comparison: its kind and
// its normalized name (conda names compare in lower case, PyPI names as
// PEP 503 normalizes them).
type requirementKey struct {
	kind PackageKind
	name string
}

var pypiNameSeparators = regexp.MustCompile(`[-_.]+`)

func (r Requirement) key() requirementKey { return packageKey(r.Kind, r.Name) }

// packageKey is the requirementKey of a package of the given kind and name,
// requested or resolved.
func packageKey(kind PackageKind, name string) requirementKey {
	name = strings.ToLower(name)
	if kind == KindPyPI {
		name = pypiNameSeparators.ReplaceAllString(name, "-")
	}
	return requirementKey{kind: kind, name: name}
}

// readChannels returns the workspace channels. A channel list or an entry
// it cannot read (not a list, or an entry that is neither a string nor a
// table with a string channel) adds "<table>.channels" to unread; pixi
// refuses such a manifest, but ParseManifest leaves that to pixi. A
// channel table that sets anything Channel does not hold adds it too:
// exclude-newer (which pixi 0.82.1 and 0.86.0 take next to channel and
// priority), a priority that is not an integer, or a key a later pixi
// adds. That channel is still listed by name.
func readChannels(table map[string]any, tableKey string, unread pathSet) []Channel {
	channels := []Channel{}
	raw, present := table["channels"]
	if !present {
		return channels
	}
	list, ok := raw.([]any)
	if !ok {
		unread.add(tableKey, "channels")
		return channels
	}
	for _, item := range list {
		switch v := item.(type) {
		case string:
			channels = append(channels, Channel{Name: v})
		case map[string]any:
			name, ok := v["channel"].(string)
			if !ok {
				unread.add(tableKey, "channels")
				continue
			}
			c := Channel{Name: name}
			for key, value := range v {
				switch p, isInt := value.(int64); {
				case key == "channel":
				case key == "priority" && isInt:
					c.Priority = &p
				default:
					unread.add(tableKey, "channels")
				}
			}
			channels = append(channels, c)
		default:
			unread.add(tableKey, "channels")
		}
	}
	return channels
}

// dependencyTables are the tables of the default feature that hold
// requested packages, and the kind of each.
var dependencyTables = []struct {
	key  string
	kind PackageKind
}{
	{"dependencies", KindConda},
	{"pypi-dependencies", KindPyPI},
}

// readDependencies returns the requested packages of the top-level
// dependency tables, conda first, then PyPI, each in the order their keys
// first appear in the document (order, from dependencyOrder). A table that
// is not a table, or an entry it cannot read, is added to unread.
func readDependencies(doc map[string]any, order map[dependencyEntry]int, unread pathSet) []Requirement {
	reqs := []Requirement{}
	for _, t := range dependencyTables {
		raw, present := doc[t.key]
		if !present {
			continue
		}
		table, ok := raw.(map[string]any)
		if !ok {
			unread.add(t.key)
			continue
		}
		for name, value := range table {
			r, ok := parseRequirement(t.kind, name, value)
			if !ok {
				unread.add(t.key, name)
				continue
			}
			reqs = append(reqs, r)
		}
	}
	// Every key of the decoded tables comes from the document, so each has
	// a place in order; the name only breaks a tie that cannot happen, so
	// the order never depends on the map's.
	place := func(r Requirement) int {
		for _, t := range dependencyTables {
			if t.kind == r.Kind {
				return order[dependencyEntry{table: t.key, name: r.Name}]
			}
		}
		return 0
	}
	slices.SortFunc(reqs, func(a, b Requirement) int {
		if a.Kind != b.Kind {
			if a.Kind == KindConda {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(place(a), place(b)), strings.Compare(a.Name, b.Name))
	})
	return reqs
}

// sortedByName returns a copy of reqs, conda packages first, then PyPI
// packages, each sorted by normalized name (requirementKey), and by name
// as written for two that normalize the same. It is the order of the
// comparisons (diffRequirements), whatever the order of the pixi.toml.
func sortedByName(reqs []Requirement) []Requirement {
	out := slices.Clone(reqs)
	slices.SortFunc(out, func(a, b Requirement) int {
		ka, kb := a.key(), b.key()
		if ka.kind != kb.kind {
			if ka.kind == KindConda {
				return -1
			}
			return 1
		}
		return cmp.Or(strings.Compare(ka.name, kb.name), strings.Compare(a.Name, b.Name))
	})
	return out
}

// parseRequirement reads one dependency entry: a string (the version
// constraint) or a table. It returns false for a value it cannot read: not
// a string or a table, a known key of the wrong type, or more than one of
// path, git and url.
func parseRequirement(kind PackageKind, name string, value any) (Requirement, bool) {
	r := Requirement{Name: name, Kind: kind}
	switch v := value.(type) {
	case string:
		r.Version = v
	case map[string]any:
		if !r.readTable(v) {
			return Requirement{}, false
		}
	default:
		return Requirement{}, false
	}
	if r.Version == "" && r.Source == nil {
		r.Version = "*"
	}
	r.Spec = r.spec()
	return r, true
}

// readTable fills r from a dependency table.
func (r *Requirement) readTable(t map[string]any) bool {
	for _, kind := range []SourceKind{SourcePath, SourceGit, SourceURL} {
		raw, present := t[string(kind)]
		if !present {
			continue
		}
		location, ok := raw.(string)
		if !ok || r.Source != nil {
			return false
		}
		r.Source = &Source{Kind: kind, Location: location}
	}
	for key, raw := range t {
		var target *string
		switch key {
		case "path", "git", "url":
			continue
		case "version":
			target = &r.Version
		case "build":
			target = &r.Build
		case "channel":
			target = &r.Channel
		case "index":
			target = &r.Index
		case "branch", "tag", "rev", "subdirectory":
			if r.Source != nil {
				target = map[string]*string{
					"branch": &r.Source.Branch, "tag": &r.Source.Tag,
					"rev": &r.Source.Rev, "subdirectory": &r.Source.Subdirectory,
				}[key]
			}
		case "editable":
			if r.Source != nil {
				b, ok := raw.(bool)
				if !ok {
					return false
				}
				r.Source.Editable = b
				continue
			}
		case "extras":
			list, ok := raw.([]any)
			if !ok {
				return false
			}
			r.Extras = make([]string, 0, len(list))
			for _, item := range list {
				s, ok := item.(string)
				if !ok {
					return false
				}
				r.Extras = append(r.Extras, s)
			}
			continue
		}
		if target == nil {
			if r.Other == nil {
				r.Other = map[string]string{}
			}
			r.Other[key] = otherValue(raw)
			continue
		}
		s, ok := raw.(string)
		if !ok {
			return false
		}
		*target = s
	}
	return true
}

// otherValue returns a value of a dependency table key that Requirement has
// no field for: a string as written, anything else in JSON.
func otherValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// spec returns the Spec of r.
func (r Requirement) spec() string {
	var parts []string
	if r.Version != "" && r.Version != "*" {
		parts = append(parts, r.Version)
	}
	if s := r.Source; s != nil {
		parts = append(parts, string(s.Kind)+"="+s.Location)
		for _, kv := range [][2]string{{"branch", s.Branch}, {"tag", s.Tag}, {"rev", s.Rev}, {"subdirectory", s.Subdirectory}} {
			if kv[1] != "" {
				parts = append(parts, kv[0]+"="+kv[1])
			}
		}
		if s.Editable {
			parts = append(parts, "editable")
		}
	}
	for _, kv := range [][2]string{{"build", r.Build}, {"channel", r.Channel}, {"extras", strings.Join(r.Extras, ",")}, {"index", r.Index}} {
		if kv[1] != "" {
			parts = append(parts, kv[0]+"="+kv[1])
		}
	}
	keys := make([]string, 0, len(r.Other))
	for k := range r.Other {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		parts = append(parts, k+"="+r.Other[k])
	}
	return strings.Join(parts, " ")
}

// pathSet collects dotted TOML paths.
type pathSet map[string]bool

func newPathSet() pathSet { return pathSet{} }

// add adds the path of the given keys, each quoted when it is not a bare
// key: ("dependencies", "ruamel.yaml") is dependencies."ruamel.yaml".
func (s pathSet) add(keys ...string) {
	quoted := make([]string, len(keys))
	for i, k := range keys {
		quoted[i] = tomlKey(k)
	}
	s[strings.Join(quoted, ".")] = true
}

func (s pathSet) sorted() []string {
	out := make([]string, 0, len(s))
	for p := range s {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

// expandedTables are the top-level tables whose keys are names (of a
// feature, or of a platform or platform selector) rather than settings, so
// they are listed per name: feature.test, target.linux-64.
var expandedTables = map[string]bool{"feature": true, "target": true}

// workspaceKeysRead are the keys of the workspace table that ParseManifest
// reads. A channel list of inline tables is an array of tables, so it has
// to be named here to stay off the list.
var workspaceKeysRead = map[string]bool{"name": true, "description": true, "platforms": true, "channels": true}

// unreadTables returns what ParseManifest did not read, as sorted dotted
// TOML paths, keys quoted when they are not bare. The rule:
//
//   - Every top-level table (or array of tables) other than the workspace
//     table ([workspace], or [project] when it is the one read),
//     [dependencies] and [pypi-dependencies] is listed by its key: tasks,
//     environments, activation, system-requirements, pypi-options,
//     host-dependencies, build-dependencies, package, tool, and any table a
//     later pixi adds. A [project] table next to [workspace] is listed
//     too. [feature] and [target] are listed one level down, one path per
//     feature or platform selector: feature.test, target.linux-64,
//     target.unix.
//   - Every table (or array of tables) inside the workspace table, other
//     than channels, is listed as workspace.<key> (or project.<key>):
//     workspace.pypi-options, workspace.dependencies, workspace.target and
//     so on. Its keys that are not tables (version, authors, preview,
//     channel-priority and the like) are not listed.
//   - An empty table is not listed: there is nothing in it to show.
//   - What ParseManifest could not read is listed by its own path: a
//     dependency entry it cannot read (dependencies.numpy), a dependency
//     table that is not a table (dependencies), or a channel list or
//     channel it cannot read, or a channel table setting Channel does not
//     hold, such as exclude-newer (workspace.channels).
//
// Top-level keys that are not tables, such as "$schema", are not listed.
// The list is the same for the same manifest, whatever the order of its
// tables and keys.
func unreadTables(doc map[string]any, tableKey string, table map[string]any, unread pathSet) []string {
	for key, value := range doc {
		switch key {
		case tableKey, "dependencies", "pypi-dependencies":
			continue
		}
		if !isNonEmptyTable(value) {
			continue
		}
		sub, isTable := value.(map[string]any)
		if !expandedTables[key] || !isTable {
			unread.add(key)
			continue
		}
		for name, v := range sub {
			if isNonEmptyTable(v) || !isTableLike(v) {
				unread.add(key, name)
			}
		}
	}
	for key, value := range table {
		if workspaceKeysRead[key] {
			continue
		}
		if isNonEmptyTable(value) {
			unread.add(tableKey, key)
		}
	}
	return unread.sorted()
}

// isNonEmptyTable reports whether v is a TOML table, or an array of
// tables, with something in it.
func isNonEmptyTable(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		return len(t) > 0
	case []any:
		if len(t) == 0 {
			return false
		}
		for _, item := range t {
			if _, ok := item.(map[string]any); !ok {
				return false
			}
		}
		return true
	}
	return false
}

// isTableLike reports whether v is a table or an array (of tables or not),
// so an empty one can be left out.
func isTableLike(v any) bool {
	switch v.(type) {
	case map[string]any, []any:
		return true
	}
	return false
}
