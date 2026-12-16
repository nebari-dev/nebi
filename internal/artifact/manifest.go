// Package artifact holds what the client and the team server compute from
// a version's files. It has no database and no network, and imports
// nothing under internal/client, so the server can use it too.
//
// It reads and writes pixi.toml manifests: the subset the local project
// SDK needs to create a project (issue #660) and a new version of one
// (issue #661), a structured Spec and its renderer, a manifest parser that
// also returns a version's environment specification (channels, platforms
// and requested packages), a helper that sets [workspace].name and
// [workspace].description in a raw manifest, and a helper that applies a
// Spec to an existing manifest. The editors leave the rest of the file as
// the user wrote it. Full form round-trip and validation of pixi.toml is
// tracked separately.
//
// It also computes the version hash, VersionID, which the client records
// and the server checks (issue #733), reads the resolved packages of a
// pixi.lock (ReadLock), compares the requested packages of two manifests
// (DiffRequirements) and writes a version's download archive
// (WriteArchive). The last three and the environment specification are
// the rows of https://github.com/nebari-dev/nebi/issues/733 that need no
// server. Compare compares two versions, their requested and their
// resolved packages (https://github.com/nebari-dev/nebi/issues/741).
package artifact

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// File names inside a project directory.
const (
	ManifestFile = "pixi.toml"
	LockFile     = "pixi.lock"
)

// ErrInvalid is wrapped by every error that reports a manifest or spec that
// cannot be parsed, rendered or edited.
var ErrInvalid = errors.New("invalid pixi.toml")

// MaxManifestSize is the largest pixi.toml, in bytes, that the functions
// of this package parse: a larger one is invalid (ErrInvalid) before it is
// read. Real manifests are a few KiB. The bound is there because the
// server parses pushed manifests, and the TOML decoder's time grows with
// the square of the number of keys (in one table, or table headers): the
// slowest manifest found just under the bound takes about 0.15 s (about
// 2 s at 256 KiB).
const MaxManifestSize = 64 << 10

// MaxManifestNesting bounds how deep a pixi.toml nests, as pixi 0.82.1
// and 0.86.0 do: arrays and inline tables nested more than 128 deep, and a
// dotted key or table header of more than 128 parts (a.b.c is 3), make a
// manifest invalid (ErrInvalid). pixi refuses each of these too (it allows
// 128 nested arrays, 63 nested inline tables and 127 dots in a key), so no
// manifest pixi reads is refused. The TOML decoder recurses once per level
// and per key part, so the check runs on the bytes before the decoder sees
// them: under MaxManifestSize, 131,000 nested arrays or a key of 131,000
// parts used 128 MiB of goroutine stack, and 1,000,000 nested arrays
// overflowed it.
const MaxManifestNesting = 128

// decodeManifest decodes a pixi.toml after checking it against
// MaxManifestSize and MaxManifestNesting. Every function of the package
// that parses a pixi.toml goes through it.
func decodeManifest(content string) (map[string]any, error) {
	if len(content) > MaxManifestSize {
		return nil, fmt.Errorf("%w: it is %d bytes, more than the %d KiB (MaxManifestSize) nebi reads", ErrInvalid, len(content), MaxManifestSize>>10)
	}
	depth, parts := tomlNesting(content)
	if depth > MaxManifestNesting {
		return nil, fmt.Errorf("%w: arrays and inline tables are nested %d deep, more than the %d (MaxManifestNesting) nebi reads", ErrInvalid, depth, MaxManifestNesting)
	}
	if parts > MaxManifestNesting {
		return nil, fmt.Errorf("%w: a key or table header has %d dotted parts, more than the %d (MaxManifestNesting) nebi reads", ErrInvalid, parts, MaxManifestNesting)
	}
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return doc, nil
}

// tomlNesting returns the deepest nesting of brackets and braces in a TOML
// document, and the most parts of a dotted key or table header, outside
// strings and comments. It stops counting past MaxManifestNesting. It
// does not check the syntax. Parts are counted as the dots since the last
// '=', ',', bracket, brace or line end, plus one: a value has at most one
// dot (1.5, or a time's fraction of a second), so it never comes near the
// bound.
func tomlNesting(content string) (depth, parts int) {
	level, dots := 0, 0
	for i := 0; i < len(content) && depth <= MaxManifestNesting && parts <= MaxManifestNesting; i++ {
		switch content[i] {
		case '#':
			for i+1 < len(content) && content[i+1] != '\n' {
				i++
			}
		case '"', '\'':
			i = stringEnd(content, i)
		case '.':
			dots++
			parts = max(parts, dots+1)
		case '[', '{':
			level++
			depth = max(depth, level)
			dots = 0
		case ']', '}':
			if level > 0 {
				level--
			}
			dots = 0
		case '=', ',', '\n':
			dots = 0
		}
	}
	return depth, parts
}

// stringEnd returns the index of the last byte of the TOML string that
// starts at content[start], a quote: a basic or literal string, or a
// multi-line one (three quotes). An unterminated string runs to the end
// of the line, or of the document when it is multi-line.
func stringEnd(content string, start int) int {
	q := content[start]
	if strings.HasPrefix(content[start:], strings.Repeat(string(q), 3)) {
		delim := content[start : start+3]
		for i := start + 3; i < len(content); i++ {
			if q == '"' && content[i] == '\\' {
				i++
				continue
			}
			if strings.HasPrefix(content[i:], delim) {
				end := i + 2
				// Up to two quotes right before the delimiter belong to
				// the string: """a""""" is a"".
				for n := 0; n < 2 && end+1 < len(content) && content[end+1] == q; n++ {
					end++
				}
				return end
			}
		}
		return len(content) - 1
	}
	for i := start + 1; i < len(content); i++ {
		switch content[i] {
		case '\\':
			if q == '"' {
				i++
			}
		case q, '\n':
			return i
		}
	}
	return len(content) - 1
}

// Package is one dependency of a Spec. Operator and Constraint together form
// the version spec: Operator ">=" and Constraint "1.26" give ">=1.26". An
// empty Operator uses Constraint as written (e.g. "1.2.*" or ">=1,<2"); both
// empty mean any version ("*").
type Package struct {
	Name       string
	Operator   string
	Constraint string
}

// Spec is the structured form of a new project's pixi.toml. The project
// name and description are passed to RenderManifest separately.
type Spec struct {
	Platforms []string
	Channels  []string
	Packages  []Package
}

// Manifest is what ParseManifest reads from a pixi.toml: the fields of the
// [workspace] table (or the legacy [project] table) that nebi uses, and the
// requested packages of the default feature. It is a version's environment
// specification, and the client API serves it as it is. The lists are
// never nil, so they encode as [] in JSON.
//
// Channels and dependencies are read but not checked: pixi lock reports a
// bad one, and the server must accept every pixi.toml that pixi accepts.
// What cannot be read is named in UnreadTables instead of making the
// manifest invalid.
type Manifest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Platforms are the names of the workspace platforms, in the order
	// written: a platform written as a string is that string, and one
	// written as a table (a subdir with virtual packages, such as
	// { subdir = "linux-64", cuda = "12" }) has the name pixi shows for it
	// and pixi.lock records, linux-64-cuda-12 here. See readPlatforms.
	Platforms []string `json:"platforms"`
	// Channels are the workspace channels, in the order written.
	Channels []Channel `json:"channels"`
	// Dependencies are the requested packages of the default feature: the
	// top-level [dependencies] (conda) and [pypi-dependencies] tables.
	// Conda packages come first, then PyPI packages, each in the order
	// pixi.toml lists them: the order their keys first appear in the file,
	// whether as a key under the table's header, a dotted key, a key of an
	// inline table or a [dependencies.<name>] header (see
	// dependencyOrder). Packages of other features ([feature.<name>]) and
	// per-platform packages ([target.<platform>]) are not here: they are
	// named in UnreadTables, so they have no place in this order.
	// Comparisons that need the packages by name sort them themselves.
	Dependencies []Requirement `json:"dependencies"`
	// UnreadTables names, as sorted dotted TOML paths, what ParseManifest
	// did not read, so a screen can say what it does not show. See
	// unreadTables for the exact rule.
	UnreadTables []string `json:"unread_tables"`
}

// ValidatePlatforms checks that no platform is listed twice. It does not
// check the names against a list: pixi adds platforms between releases, so
// `pixi lock` decides which ones it supports, and a platform it rejects
// fails the create job. An empty list is not an error here; callers that
// need a platform check for one themselves.
func ValidatePlatforms(platforms []string) error {
	seen := make(map[string]bool, len(platforms))
	for _, p := range platforms {
		if seen[p] {
			return fmt.Errorf("%w: platform %q is listed more than once", ErrInvalid, p)
		}
		seen[p] = true
	}
	return nil
}

// Validate checks a raw manifest before it is written: no platform listed
// twice. Everything else, including platform names and an empty channel
// list (valid when features set their own channels), is left to pixi lock.
func (m *Manifest) Validate() error {
	return ValidatePlatforms(m.Platforms)
}

var (
	packageNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	bareKeyPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	versionOperators   = map[string]bool{
		"==": true, "=": true, "!=": true, ">=": true, "<=": true, ">": true, "<": true, "~=": true,
	}
)

// VersionSpec returns the pixi version spec of the package.
func (p Package) VersionSpec() (string, error) {
	op := strings.TrimSpace(p.Operator)
	constraint := strings.TrimSpace(p.Constraint)
	switch {
	case op == "" && constraint == "":
		return "*", nil
	case op == "":
		return constraint, nil
	case !versionOperators[op]:
		return "", fmt.Errorf("%w: package %q: unknown version operator %q", ErrInvalid, p.Name, op)
	case constraint == "":
		return "", fmt.Errorf("%w: package %q: operator %q needs a version", ErrInvalid, p.Name, op)
	case strings.ContainsAny(constraint[:1], "=<>!~"):
		return "", fmt.Errorf("%w: package %q: version %q already has an operator; leave Operator empty or drop it from the version", ErrInvalid, p.Name, constraint)
	default:
		return op + constraint, nil
	}
}

// ParseManifest parses a pixi.toml and returns its [workspace] fields,
// falling back to the legacy [project] table, and the requested packages
// of the default feature.
//
// A manifest is invalid (ErrInvalid) when it is not TOML, has neither a
// [workspace] nor a [project] table, its name or description is not a
// string, or its platforms are not a list of strings and platform tables
// (see readPlatforms). Nothing else makes it invalid: the server checks a
// pushed pixi.toml with this function and must not refuse one that pixi
// accepts.
func ParseManifest(content string) (*Manifest, error) {
	m, _, err := parseManifest(content)
	return m, err
}

// parsedManifest is a pixi.toml as ParseManifest decodes it: the TOML
// document and the key of the workspace table it read.
type parsedManifest struct {
	doc      map[string]any
	tableKey string
}

// parseManifest is ParseManifest, also returning the decoded document.
func parseManifest(content string) (*Manifest, parsedManifest, error) {
	doc, err := decodeManifest(content)
	if err != nil {
		return nil, parsedManifest{}, err
	}
	tableKey, table, ok := workspaceTableKey(doc)
	if !ok {
		return nil, parsedManifest{}, fmt.Errorf("%w: missing [workspace] table", ErrInvalid)
	}
	m := &Manifest{Platforms: []string{}}
	if m.Name, err = optionalString(table, "name"); err != nil {
		return nil, parsedManifest{}, err
	}
	if m.Description, err = optionalString(table, "description"); err != nil {
		return nil, parsedManifest{}, err
	}
	if m.Platforms, err = readPlatforms(table["platforms"]); err != nil {
		return nil, parsedManifest{}, err
	}
	order, err := dependencyOrder(content)
	if err != nil {
		return nil, parsedManifest{}, err
	}
	unread := newPathSet()
	m.Channels = readChannels(table, tableKey, unread)
	m.Dependencies = readDependencies(doc, order, unread)
	m.UnreadTables = unreadTables(doc, tableKey, table, unread)
	return m, parsedManifest{doc: doc, tableKey: tableKey}, nil
}

func workspaceTable(doc map[string]any) (map[string]any, bool) {
	_, table, ok := workspaceTableKey(doc)
	return table, ok
}

// workspaceTableKey returns the [workspace] table, or the legacy [project]
// table when there is no [workspace] table, and its key.
func workspaceTableKey(doc map[string]any) (string, map[string]any, bool) {
	for _, key := range []string{"workspace", "project"} {
		if t, ok := doc[key].(map[string]any); ok {
			return key, t, true
		}
	}
	return "", nil, false
}

func optionalString(table map[string]any, key string) (string, error) {
	raw, present := table[key]
	if !present {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("%w: %s must be a string", ErrInvalid, key)
	}
	return s, nil
}

// RenderManifest renders a Spec as a pixi.toml with the given workspace name
// and description. An empty description is left out.
func RenderManifest(name, description string, spec Spec) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("%w: name is required", ErrInvalid)
	}
	if err := spec.validateLists(); err != nil {
		return "", err
	}
	deps, err := spec.dependencyLines()
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("[workspace]\n")
	fmt.Fprintf(&b, "name = %s\n", Quote(name))
	if description != "" {
		fmt.Fprintf(&b, "description = %s\n", Quote(description))
	}
	fmt.Fprintf(&b, "channels = %s\n", quoteList(spec.Channels))
	fmt.Fprintf(&b, "platforms = %s\n", quoteList(spec.Platforms))
	b.WriteString("\n[dependencies]\n")
	for _, line := range deps {
		b.WriteString(line + "\n")
	}

	out := b.String()
	if _, err := ParseManifest(out); err != nil {
		return "", fmt.Errorf("rendered manifest does not parse: %w", err)
	}
	return out, nil
}

// validateLists checks the platforms and channels of a Spec: at least one
// of each, none empty and none listed twice.
func (spec Spec) validateLists() error {
	if len(spec.Platforms) == 0 {
		return fmt.Errorf("%w: at least one platform is required", ErrInvalid)
	}
	for _, p := range spec.Platforms {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("%w: platform names must not be empty", ErrInvalid)
		}
	}
	if err := ValidatePlatforms(spec.Platforms); err != nil {
		return err
	}
	if len(spec.Channels) == 0 {
		return fmt.Errorf("%w: at least one channel is required", ErrInvalid)
	}
	channels := make(map[string]bool, len(spec.Channels))
	for _, c := range spec.Channels {
		if strings.TrimSpace(c) == "" {
			return fmt.Errorf("%w: channel names must not be empty", ErrInvalid)
		}
		if channels[c] {
			return fmt.Errorf("%w: channel %q is listed more than once", ErrInvalid, c)
		}
		channels[c] = true
	}
	return nil
}

// dependencyLines returns the `name = "version"` lines of the Spec's
// packages, in order, after checking each name and version.
func (spec Spec) dependencyLines() ([]string, error) {
	lines := make([]string, 0, len(spec.Packages))
	seen := make(map[string]bool, len(spec.Packages))
	for _, pkg := range spec.Packages {
		pkgName := strings.TrimSpace(pkg.Name)
		if !packageNamePattern.MatchString(pkgName) {
			return nil, fmt.Errorf("%w: invalid package name %q", ErrInvalid, pkg.Name)
		}
		key := strings.ToLower(pkgName)
		if seen[key] {
			return nil, fmt.Errorf("%w: package %q is listed more than once", ErrInvalid, pkgName)
		}
		seen[key] = true
		version, err := pkg.VersionSpec()
		if err != nil {
			return nil, err
		}
		lines = append(lines, fmt.Sprintf("%s = %s", tomlKey(pkgName), Quote(version)))
	}
	return lines, nil
}

// Quote returns s as a TOML basic string.
func Quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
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

func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = Quote(s)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func tomlKey(k string) string {
	if bareKeyPattern.MatchString(k) {
		return k
	}
	return Quote(k)
}
