package artifact

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
)

// Side is one side of a comparison: a version's files.
type Side struct {
	// Manifest is the version's pixi.toml.
	Manifest string
	// Lock is the version's pixi.lock, empty when the version has none.
	Lock string
}

// Comparison is what Compare reports: what the "to" side of a comparison
// has that its base does not. Its JSON form is the document the client
// API's compare endpoint and the CLI's --json return. No list is ever nil,
// so each encodes as [], never null.
type Comparison struct {
	// Requested compares what the two pixi.toml files ask for.
	Requested RequestedDiff `json:"requested"`
	// Resolved compares what the two pixi.lock files pin.
	Resolved ResolvedDiff `json:"resolved"`
}

// RequestedDiff compares what ParseManifest reads from the two pixi.toml
// files: the requested packages of the default feature, the channels and
// the platforms. Other features, environments and per-platform
// dependencies are not compared; OtherChanges says when the files differ
// there.
type RequestedDiff struct {
	// Added, Removed and Changed are the requested packages that differ,
	// conda packages first, then PyPI packages, each sorted by normalized
	// name, whatever order the pixi.toml files list them in (which
	// Manifest.Dependencies keeps). A package is the same on both
	// sides when its kind and its normalized name match (PyPI names as PEP
	// 503 normalizes them), so a conda package and a PyPI package of the
	// same name are two packages. It has changed when its Spec differs.
	Added   []RequirementChange `json:"added"`
	Removed []RequirementChange `json:"removed"`
	Changed []RequirementChange `json:"changed"`
	// Counts counts the requested packages added, removed, changed and
	// unchanged.
	Counts ChangeCounts `json:"counts"`
	// ChannelsAdded and ChannelsRemoved are the channel names only one side
	// has: added in the order the "to" side writes them, removed in the
	// order the base writes them.
	ChannelsAdded   []string `json:"channels_added"`
	ChannelsRemoved []string `json:"channels_removed"`
	// PlatformsAdded and PlatformsRemoved are the workspace platforms only
	// one side has, by the name pixi.lock records (Manifest.Platforms), in
	// the same orders.
	PlatformsAdded   []string `json:"platforms_added"`
	PlatformsRemoved []string `json:"platforms_removed"`
	// OtherChanges is true when the two pixi.toml files differ in
	// something the lists above do not show: a table ParseManifest does not
	// read (UnreadTables, such as a feature, an environment, per-platform
	// dependencies or tasks), a key of the workspace table other than
	// channels and platforms (such as its name or description), a
	// dependency entry ParseManifest cannot read, or the order or priority
	// of the channels both sides have. It does not say which. Formatting,
	// comments and the order of keys and tables are not changes, and a
	// package whose Spec is the same is not changed (Some_Name and
	// some-name are the same PyPI package).
	OtherChanges bool `json:"other_changes"`
}

// ChangeCounts counts the packages of one part of a comparison.
type ChangeCounts struct {
	Added     int `json:"added"`
	Removed   int `json:"removed"`
	Changed   int `json:"changed"`
	Unchanged int `json:"unchanged"`
}

// ResolvedDiff compares the resolved packages of the two pixi.lock files,
// per environment and platform.
type ResolvedDiff struct {
	// Problems says which side's lock could not be read, and why. When
	// either side has a problem, Platforms is empty: there is nothing to
	// compare with.
	Problems LockProblems `json:"problems"`
	// Platforms holds one entry per environment and platform that either
	// lock holds, ordered by environment (the default environment first,
	// then by name) and platform.
	Platforms []PlatformChanges `json:"platforms"`
}

// LockProblems names the lock problem of each side, null for a side whose
// lock was read.
type LockProblems struct {
	Base *LockProblem `json:"base"`
	To   *LockProblem `json:"to"`
}

// Codes of a LockProblem. LockInvalid and LockUnsupportedVersion are the
// codes the client API answers for the same lock when its packages are
// asked for.
const (
	// LockMissing: the version has no pixi.lock.
	LockMissing = "missing_lock"
	// LockInvalid: the pixi.lock cannot be read (ErrInvalidLock).
	LockInvalid = "invalid_lock"
	// LockUnsupportedVersion: the pixi.lock is in a format ReadLock does
	// not read (LockVersionError).
	LockUnsupportedVersion = "unsupported_lock_version"
)

// LockProblem says why a side's pixi.lock could not be read. It never
// fails a comparison: the requested part is still compared.
type LockProblem struct {
	// Code is LockMissing, LockInvalid or LockUnsupportedVersion.
	Code string `json:"code"`
	// Message says what is wrong, for a person.
	Message string `json:"message"`
	// LockVersion and SupportedLockVersions are set for
	// LockUnsupportedVersion: the format of the file and the formats nebi
	// reads.
	LockVersion           int   `json:"lock_version,omitempty"`
	SupportedLockVersions []int `json:"supported_lock_versions,omitempty"`
}

// PlatformStatus says which sides hold an environment and platform.
type PlatformStatus string

const (
	// PlatformBoth: both locks hold the environment on the platform, and
	// its packages are compared.
	PlatformBoth PlatformStatus = "both"
	// PlatformAdded: only the "to" side's lock holds it.
	PlatformAdded PlatformStatus = "added"
	// PlatformRemoved: only the base's lock holds it.
	PlatformRemoved PlatformStatus = "removed"
)

// PlatformChanges compares the resolved packages of one environment on one
// platform. For an environment or platform that only one side holds
// (Status PlatformAdded or PlatformRemoved) the lists are empty and the
// counts and sizes are 0: it is reported without a package list.
type PlatformChanges struct {
	Environment string         `json:"environment"`
	Platform    string         `json:"platform"`
	Status      PlatformStatus `json:"status"`
	// Added and Removed are the packages only one side has, sorted as
	// PlatformPackages.Packages is. A package is matched by its kind and
	// its normalized name, so a conda package and a PyPI package of the
	// same name are two packages.
	Added   []ResolvedPackage `json:"added"`
	Removed []ResolvedPackage `json:"removed"`
	// Changed are the packages both sides have with another version or
	// build, sorted by the "to" side's package.
	Changed []ResolvedChange `json:"changed"`
	// Counts counts the packages added, removed, changed and unchanged.
	// A package with the same version and build on both sides is
	// unchanged, even when it was resolved from another channel or index.
	Counts ChangeCounts `json:"counts"`
	// DownloadSizeChange is how many more bytes the "to" side downloads
	// than the base, negative when it downloads fewer: the sizes of the
	// added packages, less those of the removed packages, plus the
	// difference in size of each changed package whose size both locks
	// record. Unchanged packages count for nothing.
	DownloadSizeChange int64 `json:"download_size_change"`
	// UnknownSizes counts the added, removed and changed packages that are
	// left out of DownloadSizeChange because a lock records no size for
	// them (PyPI packages, and the odd conda package). Sizes come from the
	// locks only: nothing is fetched to fill the gaps.
	UnknownSizes int `json:"unknown_sizes"`
	// DownloadSizeChangeIsLowerBound is true when UnknownSizes is not 0 and
	// every package it counts was added: the real change can then only be
	// larger, and a screen words the number "at least". A removed or
	// changed package left out can make the real change smaller, so then it
	// is false, and a screen says what DownloadSizeChange does not count
	// instead.
	DownloadSizeChangeIsLowerBound bool `json:"download_size_change_is_lower_bound"`
}

// ResolvedChange is a resolved package that both sides have with another
// version or build.
type ResolvedChange struct {
	Name string      `json:"name"`
	Kind PackageKind `json:"kind"`
	// Base and To are the package as each lock records it.
	Base ResolvedPackage `json:"base"`
	To   ResolvedPackage `json:"to"`
	// BuildOnly is true when the version is the same and only the build
	// changed.
	BuildOnly bool `json:"build_only"`
}

// Compare reports what next, the "to" side, has that base does not. The
// two are versions of one project, in either order; comparing a version
// with itself reports no change.
//
// It returns an error wrapping ErrInvalid only when a pixi.toml cannot be
// parsed (ParseManifest), naming the side. A lock that is missing, invalid
// or in a format ReadLock does not read is reported in
// Resolved.Problems, and the requested packages are still compared.
//
// Compare reads text and returns values: it opens no file and no
// connection. Both locks are read in full (see ReadLock for its cost).
func Compare(base, next Side) (*Comparison, error) {
	baseManifest, baseDoc, err := parseManifest(base.Manifest)
	if err != nil {
		return nil, fmt.Errorf("base: %w", err)
	}
	nextManifest, nextDoc, err := parseManifest(next.Manifest)
	if err != nil {
		return nil, fmt.Errorf("to: %w", err)
	}
	c := &Comparison{Requested: compareRequested(baseManifest, nextManifest)}
	c.Requested.OtherChanges = base.Manifest != next.Manifest &&
		(!reflect.DeepEqual(residual(baseManifest, baseDoc), residual(nextManifest, nextDoc)) ||
			channelsReordered(baseManifest.Channels, nextManifest.Channels))
	c.Resolved = compareResolved(base.Lock, next.Lock)
	return c, nil
}

// compareRequested compares the packages, channels and platforms of two
// manifests.
func compareRequested(base, next *Manifest) RequestedDiff {
	d := diffRequirements(base.Dependencies, next.Dependencies)
	channelName := func(c Channel) string { return c.Name }
	return RequestedDiff{
		Added:            d.Added,
		Removed:          d.Removed,
		Changed:          d.Changed,
		Counts:           ChangeCounts{Added: len(d.Added), Removed: len(d.Removed), Changed: len(d.Changed), Unchanged: d.Unchanged},
		ChannelsAdded:    onlyIn(mapSlice(next.Channels, channelName), mapSlice(base.Channels, channelName)),
		ChannelsRemoved:  onlyIn(mapSlice(base.Channels, channelName), mapSlice(next.Channels, channelName)),
		PlatformsAdded:   onlyIn(next.Platforms, base.Platforms),
		PlatformsRemoved: onlyIn(base.Platforms, next.Platforms),
	}
}

// mapSlice returns f of each element of in, in order.
func mapSlice[T, U any](in []T, f func(T) U) []U {
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

// onlyIn returns the strings of a that b does not have, in the order of a,
// each once. It is never nil.
func onlyIn(a, b []string) []string {
	out := []string{}
	for _, s := range a {
		if !slices.Contains(b, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// manifestResidual is what is left of a decoded pixi.toml once what
// RequestedDiff shows is taken out: what OtherChanges compares. The
// workspace table is kept apart from the rest, so a [project] table and a
// [workspace] table with the same content are the same.
type manifestResidual struct {
	workspace, rest map[string]any
}

// residual returns the decoded pixi.toml without what RequestedDiff shows:
// the platforms, the channels when ParseManifest read all of them, and the
// dependency entries it read. Empty tables are removed: an empty table
// holds nothing.
func residual(m *Manifest, p parsedManifest) manifestResidual {
	rest := maps.Clone(p.doc)
	table := maps.Clone(p.doc[p.tableKey].(map[string]any))
	delete(rest, p.tableKey)
	delete(table, "platforms")
	if !slices.Contains(m.UnreadTables, tomlKey(p.tableKey)+".channels") {
		delete(table, "channels")
	}
	for _, t := range dependencyTables {
		deps, ok := rest[t.key].(map[string]any)
		if !ok {
			continue
		}
		deps = maps.Clone(deps)
		for _, r := range m.Dependencies {
			if r.Kind == t.kind {
				delete(deps, r.Name)
			}
		}
		rest[t.key] = deps
	}
	pruneEmpty(table)
	pruneEmpty(rest)
	return manifestResidual{workspace: table, rest: rest}
}

// pruneEmpty removes the tables of t that are empty, or hold only empty
// tables. It changes t only: a nested table is copied before it is pruned.
func pruneEmpty(t map[string]any) {
	for k, v := range t {
		sub, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if len(sub) > 0 {
			sub = maps.Clone(sub)
			pruneEmpty(sub)
			t[k] = sub
		}
		if len(sub) == 0 {
			delete(t, k)
		}
	}
}

// channelsReordered reports whether the channels both sides have are in
// another order, or have another priority, on the "to" side.
func channelsReordered(base, next []Channel) bool {
	common := func(cs, other []Channel) []Channel {
		var out []Channel
		for _, c := range cs {
			if slices.ContainsFunc(other, func(o Channel) bool { return o.Name == c.Name }) {
				out = append(out, c)
			}
		}
		return out
	}
	return !reflect.DeepEqual(common(base, next), common(next, base))
}

// compareResolved reads both locks and compares them.
func compareResolved(base, next string) ResolvedDiff {
	d := ResolvedDiff{Platforms: []PlatformChanges{}}
	baseLock, baseProblem := readSideLock(base)
	nextLock, nextProblem := readSideLock(next)
	d.Problems = LockProblems{Base: baseProblem, To: nextProblem}
	if baseProblem != nil || nextProblem != nil {
		return d
	}
	type envPlatform struct{ environment, platform string }
	baseBy := map[envPlatform]PlatformPackages{}
	for _, pp := range baseLock.Packages {
		baseBy[envPlatform{pp.Environment, pp.Platform}] = pp
	}
	nextBy := map[envPlatform]PlatformPackages{}
	for _, pp := range nextLock.Packages {
		nextBy[envPlatform{pp.Environment, pp.Platform}] = pp
	}
	keys := slices.Collect(maps.Keys(baseBy))
	for k := range nextBy {
		if _, ok := baseBy[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.environment != b.environment {
			if (a.environment == DefaultEnvironment) != (b.environment == DefaultEnvironment) {
				return a.environment == DefaultEnvironment
			}
			return a.environment < b.environment
		}
		return a.platform < b.platform
	})
	// A lock lists no packages for an environment that resolves to none
	// (pixi writes "packages: {}" for a project with no dependencies), so a
	// side without an entry still has the environment and the platform
	// when its lock names both and lists packages for that environment on
	// no platform at all: it has them with no packages, and every package
	// of the other side was added or removed. An environment the lock
	// lists packages for on other platforms only lacks the platform, as
	// does a lock that names no such environment or platform.
	has := func(lock *Lock, by map[envPlatform]PlatformPackages, k envPlatform) bool {
		if !slices.Contains(lock.Environments, k.environment) || !slices.Contains(lock.Platforms, k.platform) {
			return false
		}
		for other := range by {
			if other.environment == k.environment {
				return false
			}
		}
		return true
	}
	none := func(k envPlatform) PlatformPackages {
		return PlatformPackages{Environment: k.environment, Platform: k.platform, Packages: []ResolvedPackage{}}
	}
	for _, k := range keys {
		b, inBase := baseBy[k]
		n, inNext := nextBy[k]
		switch {
		case inBase && inNext:
			d.Platforms = append(d.Platforms, comparePlatform(b, n))
		case inNext && has(baseLock, baseBy, k):
			d.Platforms = append(d.Platforms, comparePlatform(none(k), n))
		case inNext:
			d.Platforms = append(d.Platforms, emptyPlatformChanges(k.environment, k.platform, PlatformAdded))
		case has(nextLock, nextBy, k):
			d.Platforms = append(d.Platforms, comparePlatform(b, none(k)))
		default:
			d.Platforms = append(d.Platforms, emptyPlatformChanges(k.environment, k.platform, PlatformRemoved))
		}
	}
	return d
}

// readSideLock reads one side's lock, or says why it cannot.
func readSideLock(content string) (*Lock, *LockProblem) {
	if content == "" {
		return nil, &LockProblem{Code: LockMissing, Message: "the version has no pixi.lock"}
	}
	lock, err := ReadLock(content, "")
	if err == nil {
		return lock, nil
	}
	var lv *LockVersionError
	if errors.As(err, &lv) {
		return nil, &LockProblem{Code: LockUnsupportedVersion, Message: err.Error(), LockVersion: lv.Version, SupportedLockVersions: slices.Clone(SupportedLockVersions)}
	}
	return nil, &LockProblem{Code: LockInvalid, Message: err.Error()}
}

func emptyPlatformChanges(environment, platform string, status PlatformStatus) PlatformChanges {
	return PlatformChanges{
		Environment: environment, Platform: platform, Status: status,
		Added: []ResolvedPackage{}, Removed: []ResolvedPackage{}, Changed: []ResolvedChange{},
	}
}

// comparePlatform compares the packages of one environment on one platform
// that both locks hold. Packages are matched by kind and normalized name.
// A lock holds one package of a kind and name per environment and
// platform; should one hold more, they are paired in their sorted order,
// and the ones left over are added or removed.
func comparePlatform(base, next PlatformPackages) PlatformChanges {
	pc := emptyPlatformChanges(base.Environment, base.Platform, PlatformBoth)
	group := func(pkgs []ResolvedPackage) (map[requirementKey][]ResolvedPackage, []requirementKey) {
		by := map[requirementKey][]ResolvedPackage{}
		var order []requirementKey
		for _, p := range pkgs {
			k := packageKey(p.Kind, p.Name)
			if _, seen := by[k]; !seen {
				order = append(order, k)
			}
			by[k] = append(by[k], p)
		}
		return by, order
	}
	baseBy, baseOrder := group(base.Packages)
	nextBy, nextOrder := group(next.Packages)

	var plus, minus int64
	// unknownNotAdded counts the removed and changed packages left out of
	// the change in size.
	var unknownNotAdded int
	size := func(p ResolvedPackage, total *int64, added bool) {
		if p.Size == nil {
			pc.UnknownSizes++
			if !added {
				unknownNotAdded++
			}
			return
		}
		*total += *p.Size
	}
	for _, k := range nextOrder {
		was := baseBy[k]
		for i, p := range nextBy[k] {
			if i >= len(was) {
				pc.Added = append(pc.Added, p)
				size(p, &plus, true)
				continue
			}
			b := was[i]
			if b.Version == p.Version && b.Build == p.Build {
				pc.Counts.Unchanged++
				continue
			}
			pc.Changed = append(pc.Changed, ResolvedChange{Name: p.Name, Kind: p.Kind, Base: b, To: p, BuildOnly: b.Version == p.Version})
			if b.Size == nil || p.Size == nil {
				pc.UnknownSizes++
				unknownNotAdded++
				continue
			}
			plus += *p.Size
			minus += *b.Size
		}
	}
	for _, k := range baseOrder {
		for _, p := range baseBy[k][min(len(nextBy[k]), len(baseBy[k])):] {
			pc.Removed = append(pc.Removed, p)
			size(p, &minus, false)
		}
	}
	sort.Slice(pc.Added, func(i, j int) bool { return lessResolved(pc.Added[i], pc.Added[j]) })
	sort.Slice(pc.Removed, func(i, j int) bool { return lessResolved(pc.Removed[i], pc.Removed[j]) })
	sort.Slice(pc.Changed, func(i, j int) bool { return lessResolved(pc.Changed[i].To, pc.Changed[j].To) })
	pc.Counts.Added, pc.Counts.Removed, pc.Counts.Changed = len(pc.Added), len(pc.Removed), len(pc.Changed)
	// plus and minus are each at most one lock's DownloadSize for this
	// environment and platform, which ReadLock keeps within int64, so
	// neither the sums nor the difference overflow.
	pc.DownloadSizeChange = plus - minus
	pc.DownloadSizeChangeIsLowerBound = pc.UnknownSizes > 0 && unknownNotAdded == 0
	return pc
}
