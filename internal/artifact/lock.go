package artifact

import (
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// SupportedLockVersions are the pixi.lock formats ReadLock reads: the
// `version:` field of the file. Format 7 is what the pixi nebi pins
// (0.82.1) and the latest release checked (0.86.0) write; format 6 is what
// pixi wrote before it (0.67.2 was checked) and has the same layout apart
// from how environments name their platforms. Formats 5 and older store
// packages in another layout and are not read.
var SupportedLockVersions = []int{6, 7}

// ErrInvalidLock is wrapped by every error that reports a pixi.lock that
// is not one YAML document, has no integer version, does not have the
// layout of its version, records a size that is not a whole number of
// bytes, or whose sizes for one environment and platform add up past the
// int64 maximum.
var ErrInvalidLock = errors.New("invalid pixi.lock")

// ErrUnsupportedLockVersion is matched (errors.Is) by a LockVersionError.
var ErrUnsupportedLockVersion = errors.New("unsupported pixi.lock version")

// LockVersionError reports a pixi.lock whose format version ReadLock does
// not read. It is never read as an empty package list.
type LockVersionError struct {
	Version int
}

func (e *LockVersionError) Error() string {
	return fmt.Sprintf("%s %d: nebi reads versions %s", ErrUnsupportedLockVersion, e.Version, joinInts(SupportedLockVersions))
}

// Is makes errors.Is(err, ErrUnsupportedLockVersion) true.
func (e *LockVersionError) Is(target error) bool { return target == ErrUnsupportedLockVersion }

// DefaultEnvironment is the name of the environment pixi creates from the
// default feature.
const DefaultEnvironment = "default"

// Lock is what ReadLock reads from a pixi.lock: the resolved packages of
// each environment and platform. The client API serves it as it is. The
// lists are never nil, so they encode as [] in JSON.
type Lock struct {
	// Version is the lock format version, the file's version: field.
	Version int `json:"lock_version"`
	// Environments and Platforms list every environment and platform in
	// the lock, whatever the platform filter, sorted, with the default
	// environment first.
	Environments []string `json:"environments"`
	Platforms    []string `json:"platforms"`
	// Packages holds one entry per environment and platform the filter
	// keeps, ordered by environment (default first, then by name) and
	// platform.
	Packages []PlatformPackages `json:"packages"`
}

// PlatformPackages are the resolved packages of one environment on one
// platform.
type PlatformPackages struct {
	Environment string `json:"environment"`
	Platform    string `json:"platform"`
	// Packages are sorted by name, then conda before PyPI, then version,
	// build and location.
	Packages []ResolvedPackage `json:"packages"`
	// DownloadSize is the sum, in bytes, of the sizes the lock records.
	// UnknownSizes counts the packages whose size it does not record (PyPI
	// packages, and the odd conda package). When UnknownSizes is not 0,
	// DownloadSize is a lower bound of the real download size, and a
	// screen must say so: nothing is fetched to fill the gaps.
	DownloadSize int64 `json:"download_size"`
	UnknownSizes int   `json:"unknown_sizes"`
}

// SizeIsLowerBound reports whether DownloadSize leaves packages out.
func (p PlatformPackages) SizeIsLowerBound() bool { return p.UnknownSizes > 0 }

// ResolvedPackage is one package of an environment on a platform, as the
// lock records it.
type ResolvedPackage struct {
	Name string `json:"name"`
	// Version is empty when the lock records none: a PyPI package built
	// from a local path, or a conda package built from source whose
	// metadata pixi has not read.
	Version string      `json:"version"`
	Build   string      `json:"build,omitempty"`
	Kind    PackageKind `json:"kind"`
	// Channel is the URL of the conda channel the package was resolved
	// from, as https://conda.anaconda.org/conda-forge/. It is empty for a
	// conda package built from source.
	Channel string `json:"channel,omitempty"`
	// Index is the URL of the PyPI index a PyPI package was resolved
	// from: the index the lock records for it, or the environment's first
	// index for a package downloaded over HTTP. In format 6, which records
	// no index per package, it is set only when the environment has a
	// single index. It is empty for a package from git or a local path.
	Index string `json:"index,omitempty"`
	// Location is the URL, path or git reference the lock records, the
	// conda:, conda_source: or pypi: value. For a conda package built from
	// source it is the source location.
	Location string `json:"location"`
	// Size is the download size in bytes, nil (null in JSON) when the lock
	// does not record one. It is never 0 for "unknown".
	Size *int64 `json:"size"`
}

// Raw lock structure, for formats 6 and 7. Only the fields ReadLock uses
// are decoded; yaml.v3 skips the rest.
type (
	rawLockHeader struct {
		Version      yaml.Node `yaml:"version"`
		Platforms    yaml.Node `yaml:"platforms"`
		Environments yaml.Node `yaml:"environments"`
		Packages     yaml.Node `yaml:"packages"`
	}
	rawPlatform struct {
		Name string `yaml:"name"`
	}
	rawEnvironment struct {
		Indexes  []string                 `yaml:"indexes"`
		Packages map[string][]rawSelector `yaml:"packages"`
	}
	// rawSelector is an entry of an environment's package list: one of
	// conda, conda_source (format 7) or pypi. In format 6 a conda selector
	// can also carry name, version, build and subdir, to tell apart
	// packages that share a location.
	rawSelector struct {
		Conda       *string `yaml:"conda"`
		CondaSource *string `yaml:"conda_source"`
		PyPI        *string `yaml:"pypi"`
		Name        string  `yaml:"name"`
		Version     string  `yaml:"version"`
		Build       string  `yaml:"build"`
		Subdir      string  `yaml:"subdir"`
	}
	rawPackage struct {
		Conda       *string   `yaml:"conda"`
		CondaSource *string   `yaml:"conda_source"`
		PyPI        *string   `yaml:"pypi"`
		Name        string    `yaml:"name"`
		Version     string    `yaml:"version"`
		Build       string    `yaml:"build"`
		Subdir      string    `yaml:"subdir"`
		Channel     yaml.Node `yaml:"channel"`
		Index       string    `yaml:"index"`
		Size        lockSize  `yaml:"size"`
	}
)

// lockInt returns the value of a YAML integer: a scalar the YAML core
// schema resolves to !!int. A float (1.9), a string ("7"), null and a
// number out of range are not one; decoding into an int would read null as
// 0 and 1.9 as 1.
func lockInt(n yaml.Node) (int64, bool) {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" {
		return 0, false
	}
	var v int64
	if err := n.Decode(&v); err != nil {
		return 0, false
	}
	return v, true
}

// lockSize is the size of a package entry: nil when the entry records
// none (no size key, or null). Decoding refuses a size that is not an
// integer of zero or more, so a lock with one is invalid whatever the
// platform filter.
type lockSize struct{ value *int64 }

func (s *lockSize) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		s.value = nil
		return nil
	}
	v, ok := lockInt(*n)
	if !ok || v < 0 {
		return fmt.Errorf("line %d: size %q is not a whole number of bytes", n.Line, n.Value)
	}
	s.value = &v
	return nil
}

// selectorKey returns the kind and location of a selector or package
// entry, or false when it has none or more than one.
func selectorKey(conda, condaSource, pypi *string) (string, bool) {
	var key string
	n := 0
	for _, f := range []struct {
		kind string
		v    *string
	}{{"conda", conda}, {"conda_source", condaSource}, {"pypi", pypi}} {
		if f.v != nil {
			key = f.kind + "\x00" + *f.v
			n++
		}
	}
	return key, n == 1
}

// ReadLock reads a pixi.lock and returns the resolved packages of each
// environment and platform. A non-empty platform keeps that platform only;
// a platform the lock does not have gives no entries, and the caller can
// check Platforms to tell the two apart. Nothing is fetched or solved: a
// size the lock does not record stays unknown.
//
// A lock whose version is not in SupportedLockVersions returns a
// *LockVersionError, and a lock that cannot be read returns an error
// wrapping ErrInvalidLock. Neither is ever read as an empty package list.
//
// The work after the YAML decode is linear in the number of packages: map
// lookups per package. The decode is not linear for every input: yaml.v3
// checks each key of a mapping against the keys before it, so a lock made
// up with one mapping of many keys takes far longer than a real lock of
// the same size (about 1 s for 256 KiB and 20 to 40 s for 1 MiB of
// "kN: 1" lines, where a real 4 MiB lock takes well under a second).
// Real locks are several MiB, so a bound on the size alone does not make
// ReadLock safe for a lock from someone else, such as one pushed to the
// server: that would also need a bound on the keys of a mapping, checked
// before the decode. The client reads its own locks.
func ReadLock(content, platform string) (*Lock, error) {
	var header rawLockHeader
	dec := yaml.NewDecoder(strings.NewReader(content))
	if err := dec.Decode(&header); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: the file is empty", ErrInvalidLock)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalidLock, err)
	}
	// pixi reads one YAML document and refuses a file with more.
	var next yaml.Node
	if err := dec.Decode(&next); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: the file holds more than one YAML document", ErrInvalidLock)
	}
	if header.Version.Kind == 0 {
		return nil, fmt.Errorf("%w: no version field", ErrInvalidLock)
	}
	v, ok := lockInt(header.Version)
	if !ok || v < math.MinInt32 || v > math.MaxInt32 {
		return nil, fmt.Errorf("%w: the version field is not an integer", ErrInvalidLock)
	}
	version := int(v)
	if !slices.Contains(SupportedLockVersions, version) {
		return nil, &LockVersionError{Version: version}
	}

	var platforms []rawPlatform
	if version >= 7 {
		if err := header.Platforms.Decode(&platforms); err != nil {
			return nil, fmt.Errorf("%w: platforms: %v", ErrInvalidLock, err)
		}
	}
	var environments map[string]rawEnvironment
	if header.Environments.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: environments is missing or not a mapping", ErrInvalidLock)
	}
	if err := header.Environments.Decode(&environments); err != nil {
		return nil, fmt.Errorf("%w: environments: %v", ErrInvalidLock, err)
	}
	var packages []rawPackage
	switch header.Packages.Kind {
	case 0:
	case yaml.SequenceNode:
		if err := header.Packages.Decode(&packages); err != nil {
			return nil, fmt.Errorf("%w: packages: %v", ErrInvalidLock, err)
		}
	default:
		return nil, fmt.Errorf("%w: packages is not a list", ErrInvalidLock)
	}

	byKey := make(map[string][]int, len(packages))
	for i, p := range packages {
		key, ok := selectorKey(p.Conda, p.CondaSource, p.PyPI)
		if !ok {
			return nil, fmt.Errorf("%w: package %d needs exactly one of conda, conda_source and pypi", ErrInvalidLock, i+1)
		}
		byKey[key] = append(byKey[key], i)
	}

	lock := &Lock{Version: version, Environments: []string{}, Platforms: []string{}, Packages: []PlatformPackages{}}
	allPlatforms := map[string]bool{}
	for _, p := range platforms {
		allPlatforms[p.Name] = true
	}
	resolved := make(map[int]ResolvedPackage, len(packages))
	for _, envName := range sortedEnvironments(environments) {
		lock.Environments = append(lock.Environments, envName)
		env := environments[envName]
		platformNames := make([]string, 0, len(env.Packages))
		for name := range env.Packages {
			platformNames = append(platformNames, name)
			allPlatforms[name] = true
		}
		slices.Sort(platformNames)
		for _, platformName := range platformNames {
			if platform != "" && platformName != platform {
				continue
			}
			pp, err := readPlatform(version, envName, platformName, env, packages, byKey, resolved)
			if err != nil {
				return nil, err
			}
			lock.Packages = append(lock.Packages, pp)
		}
	}
	for name := range allPlatforms {
		lock.Platforms = append(lock.Platforms, name)
	}
	slices.Sort(lock.Platforms)
	return lock, nil
}

// sortedEnvironments returns the environment names, default first, then
// sorted.
func sortedEnvironments(environments map[string]rawEnvironment) []string {
	names := make([]string, 0, len(environments))
	for name := range environments {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if (names[i] == DefaultEnvironment) != (names[j] == DefaultEnvironment) {
			return names[i] == DefaultEnvironment
		}
		return names[i] < names[j]
	})
	return names
}

// readPlatform resolves the package list of one environment on one
// platform. resolved caches packages that are not PyPI packages, whose
// index depends on the environment.
func readPlatform(version int, envName, platformName string, env rawEnvironment, packages []rawPackage, byKey map[string][]int, resolved map[int]ResolvedPackage) (PlatformPackages, error) {
	selectors := env.Packages[platformName]
	pp := PlatformPackages{Environment: envName, Platform: platformName, Packages: make([]ResolvedPackage, 0, len(selectors))}
	seen := make(map[int]bool, len(selectors))
	for _, sel := range selectors {
		i, err := findPackage(sel, packages, byKey)
		if err != nil {
			return PlatformPackages{}, fmt.Errorf("%w: environment %q, platform %q: %v", ErrInvalidLock, envName, platformName, err)
		}
		if seen[i] {
			continue
		}
		seen[i] = true
		pkg, cached := resolved[i]
		if !cached {
			pkg, err = resolvePackage(version, packages[i], env)
			if err != nil {
				return PlatformPackages{}, fmt.Errorf("%w: environment %q, platform %q: %v", ErrInvalidLock, envName, platformName, err)
			}
			if pkg.Kind != KindPyPI {
				resolved[i] = pkg
			}
		}
		pp.Packages = append(pp.Packages, pkg)
		switch {
		case pkg.Size == nil:
			pp.UnknownSizes++
		case *pkg.Size > math.MaxInt64-pp.DownloadSize:
			// No real environment comes near 8 EiB: a lock that adds up
			// past it is damaged or made up, so it is not read.
			return PlatformPackages{}, fmt.Errorf("%w: environment %q, platform %q: the package sizes add up to more than %d bytes", ErrInvalidLock, envName, platformName, int64(math.MaxInt64))
		default:
			pp.DownloadSize += *pkg.Size
		}
	}
	sort.Slice(pp.Packages, func(i, j int) bool { return lessResolved(pp.Packages[i], pp.Packages[j]) })
	return pp, nil
}

func lessResolved(a, b ResolvedPackage) bool {
	if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
		return x < y
	}
	if a.Name != b.Name {
		return a.Name < b.Name
	}
	if a.Kind != b.Kind {
		return a.Kind == KindConda
	}
	for _, f := range [][2]string{{a.Version, b.Version}, {a.Build, b.Build}, {a.Location, b.Location}} {
		if f[0] != f[1] {
			return f[0] < f[1]
		}
	}
	return false
}

// findPackage returns the index of the package a selector names. Several
// packages can share a location in format 6 (conda packages built from the
// same source path); the selector's name, version, build and subdir then
// pick one.
func findPackage(sel rawSelector, packages []rawPackage, byKey map[string][]int) (int, error) {
	key, ok := selectorKey(sel.Conda, sel.CondaSource, sel.PyPI)
	if !ok {
		return 0, errors.New("a package entry needs exactly one of conda, conda_source and pypi")
	}
	candidates := byKey[key]
	if len(candidates) > 1 {
		var matching []int
		for _, i := range candidates {
			p := packages[i]
			name, version, build := condaIdentity(p)
			if (sel.Name == "" || sel.Name == name) && (sel.Version == "" || sel.Version == version) &&
				(sel.Build == "" || sel.Build == build) && (sel.Subdir == "" || sel.Subdir == p.Subdir) {
				matching = append(matching, i)
			}
		}
		candidates = matching
	}
	location := key[strings.IndexByte(key, 0)+1:]
	switch len(candidates) {
	case 0:
		return 0, fmt.Errorf("no package recorded for %s", location)
	case 1:
		return candidates[0], nil
	default:
		return 0, fmt.Errorf("more than one package recorded for %s", location)
	}
}

// resolvePackage turns a package entry into a ResolvedPackage.
func resolvePackage(version int, p rawPackage, env rawEnvironment) (ResolvedPackage, error) {
	switch {
	case p.Conda != nil:
		name, ver, build := condaIdentity(p)
		if name == "" {
			return ResolvedPackage{}, fmt.Errorf("conda package %s has no name and its file name gives none", *p.Conda)
		}
		channel, err := condaChannel(p)
		if err != nil {
			return ResolvedPackage{}, err
		}
		return ResolvedPackage{Name: name, Version: ver, Build: build, Kind: KindConda, Channel: channel, Location: *p.Conda, Size: p.Size.value}, nil
	case p.CondaSource != nil:
		name, location, ok := parseSourceIdentifier(*p.CondaSource)
		if !ok {
			return ResolvedPackage{}, fmt.Errorf("conda source package %q is not of the form name[hash] @ location", *p.CondaSource)
		}
		return ResolvedPackage{Name: name, Version: p.Version, Build: p.Build, Kind: KindConda, Location: location, Size: p.Size.value}, nil
	default:
		if p.Name == "" {
			return ResolvedPackage{}, fmt.Errorf("PyPI package %s has no name", *p.PyPI)
		}
		return ResolvedPackage{Name: p.Name, Version: p.Version, Kind: KindPyPI, Index: pypiIndex(version, p, env), Location: *p.PyPI, Size: p.Size.value}, nil
	}
}

// condaIdentity returns the name, version and build of a conda package:
// the fields the lock records, or else the ones its file name gives
// (<name>-<version>-<build>.conda or .tar.bz2).
func condaIdentity(p rawPackage) (name, version, build string) {
	if p.Conda != nil {
		name, version, build = archiveIdentity(*p.Conda)
	}
	if p.Name != "" {
		name = p.Name
	}
	if p.Version != "" {
		version = p.Version
	}
	if p.Build != "" {
		build = p.Build
	}
	return name, version, build
}

// archiveIdentity splits the file name of a conda archive location into
// name, version and build, as rattler does: the build is after the last
// '-', the version after the one before it. It returns empty strings for a
// location that is not a conda archive.
func archiveIdentity(location string) (name, version, build string) {
	file := path.Base(stripURLSuffix(location))
	var stem string
	switch {
	case strings.HasSuffix(file, ".conda"):
		stem = strings.TrimSuffix(file, ".conda")
	case strings.HasSuffix(file, ".tar.bz2"):
		stem = strings.TrimSuffix(file, ".tar.bz2")
	default:
		return "", "", ""
	}
	b := strings.LastIndexByte(stem, '-')
	if b <= 0 {
		return "", "", ""
	}
	v := strings.LastIndexByte(stem[:b], '-')
	if v <= 0 {
		return "", "", ""
	}
	return stem[:v], stem[v+1 : b], stem[b+1:]
}

// stripURLSuffix drops a URL's query and fragment.
func stripURLSuffix(location string) string {
	if i := strings.IndexAny(location, "?#"); i >= 0 {
		return location[:i]
	}
	return location
}

// isURL reports whether a lock location is a URL rather than a path.
func isURL(location string) bool { return strings.Contains(location, "://") }

// condaChannel returns the channel of a conda package: the channel the
// lock records (null for none), or else its URL without the subdir and
// file name, with a trailing slash, as rattler derives it.
func condaChannel(p rawPackage) (string, error) {
	switch p.Channel.Kind {
	case 0:
	case yaml.ScalarNode:
		if p.Channel.Tag == "!!null" {
			return "", nil
		}
		return p.Channel.Value, nil
	default:
		return "", fmt.Errorf("conda package %s: channel is not a string", *p.Conda)
	}
	if !isURL(*p.Conda) {
		return "", nil
	}
	u := stripURLSuffix(*p.Conda)
	for range 2 {
		i := strings.LastIndexByte(u, '/')
		if i < 0 || i <= strings.Index(u, "://")+2 {
			return "", nil
		}
		u = u[:i]
	}
	return u + "/", nil
}

// parseSourceIdentifier splits a format 7 conda source identifier,
// "<name>[<hash>] @ <location>".
func parseSourceIdentifier(id string) (name, location string, ok bool) {
	head, location, ok := strings.Cut(id, " @ ")
	if !ok {
		return "", "", false
	}
	name, _, ok = strings.Cut(head, "[")
	if !ok || name == "" || !strings.HasSuffix(head, "]") {
		return "", "", false
	}
	return name, location, true
}

// pypiIndex returns the index of a PyPI package: the one the lock records,
// or, for a package downloaded over HTTP, the environment's first index
// (format 7, as pixi reads it, with https://pypi.org/simple when the
// environment lists none) or its only index (format 6).
func pypiIndex(version int, p rawPackage, env rawEnvironment) string {
	if p.Index != "" {
		return p.Index
	}
	location := *p.PyPI
	if !strings.HasPrefix(location, "https://") && !strings.HasPrefix(location, "http://") {
		return ""
	}
	switch {
	case version >= 7 && len(env.Indexes) > 0:
		return env.Indexes[0]
	case version >= 7:
		return "https://pypi.org/simple"
	case len(env.Indexes) == 1:
		return env.Indexes[0]
	}
	return ""
}

func joinInts(ns []int) string {
	s := make([]string, len(ns))
	for i, n := range ns {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, " and ")
}
