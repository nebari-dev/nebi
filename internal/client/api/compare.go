package api

// Codes of a LockProblem: why one side's pixi.lock could not be read. They
// are not error codes: a comparison reports them in its body, next to the
// side they belong to. LockInvalid and LockUnsupportedVersion are the codes
// GET /projects/{id}/versions/{version}/packages answers for the same lock
// (CodeInvalidLock and CodeUnsupportedLockVersion).
const (
	// LockMissing: the version has no pixi.lock.
	LockMissing = "missing_lock"
	// LockInvalid: the pixi.lock cannot be read.
	LockInvalid = CodeInvalidLock
	// LockUnsupportedVersion: the pixi.lock is in a format nebi does not
	// read.
	LockUnsupportedVersion = CodeUnsupportedLockVersion
)

// Statuses of a PlatformChanges: which sides hold an environment and
// platform.
const (
	// PlatformBoth: both locks hold it, and its packages are compared.
	PlatformBoth = "both"
	// PlatformAdded: only the "to" side's lock holds it.
	PlatformAdded = "added"
	// PlatformRemoved: only the base's lock holds it.
	PlatformRemoved = "removed"
)

// VersionComparison is the body of GET /projects/{id}/compare, and what
// nebi project version compare --json prints: what the "to" version has
// that the base version does not. It has two parts: the requested packages,
// channels and platforms of the two pixi.toml files, and the resolved
// packages of the two pixi.lock files. The lists are never null.
type VersionComparison struct {
	// BaseVersionID and ToVersionID are the full IDs of the versions base
	// and to named.
	BaseVersionID string `json:"base_version_id" example:"4b1d0c6e9a8f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4"`
	ToVersionID   string `json:"to_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Requested compares what the two pixi.toml files ask for.
	Requested RequestedComparison `json:"requested"`
	// Resolved compares what the two pixi.lock files pin.
	Resolved ResolvedComparison `json:"resolved"`
}

// RequestedComparison compares what the two pixi.toml files request, as GET
// /projects/{id}/versions/{version}/spec reads them: the requested packages
// of the default feature, the channels and the platforms. Other features,
// environments and per-platform dependencies are not compared;
// OtherChanges says when the files differ there.
type RequestedComparison struct {
	// Added, Removed and Changed are the requested packages that differ,
	// conda packages first, then PyPI packages, each by name. A package is
	// the same on both sides when its kind and its normalized name match,
	// so a conda package and a PyPI package of the same name are two
	// packages. It has changed when its spec differs.
	Added   []RequirementChange `json:"added"`
	Removed []RequirementChange `json:"removed"`
	Changed []RequirementChange `json:"changed"`
	// Counts counts the requested packages added, removed, changed and
	// unchanged.
	Counts ChangeCounts `json:"counts"`
	// ChannelsAdded and ChannelsRemoved are the channels only one side
	// has: added in the order the "to" side writes them, removed in the
	// order the base writes them.
	ChannelsAdded   []string `json:"channels_added" example:"bioconda"`
	ChannelsRemoved []string `json:"channels_removed" example:""`
	// PlatformsAdded and PlatformsRemoved are the workspace platforms only
	// one side has, in the same orders.
	PlatformsAdded   []string `json:"platforms_added" example:"win-64"`
	PlatformsRemoved []string `json:"platforms_removed" example:""`
	// OtherChanges is true when the two pixi.toml files differ in
	// something the lists above do not show, such as another feature, an
	// environment, per-platform dependencies, tasks, the workspace name or
	// the order of the channels. It does not say which, and a screen must
	// say that the files differ there. Formatting, comments and the order
	// of keys are not changes.
	OtherChanges bool `json:"other_changes" example:"false"`
}

// RequirementChange is one requested package that differs between the two
// sides.
type RequirementChange struct {
	// Name is the package name as the "to" side writes it, or as the base
	// writes it when the package was removed.
	Name string `json:"name" example:"numpy"`
	Kind string `json:"kind" enums:"conda,pypi" example:"conda"`
	// Base and To are the requirement on each side, null on the side that
	// does not request the package. Their spec is the one-line form.
	Base *RequestedPackage `json:"base" extensions:"x-nullable"`
	To   *RequestedPackage `json:"to" extensions:"x-nullable"`
}

// ChangeCounts counts the packages of one part of a comparison.
type ChangeCounts struct {
	Added     int `json:"added" example:"1"`
	Removed   int `json:"removed" example:"0"`
	Changed   int `json:"changed" example:"2"`
	Unchanged int `json:"unchanged" example:"40"`
}

// ResolvedComparison compares the resolved packages of the two pixi.lock
// files, per environment and platform. Nothing is solved or fetched.
type ResolvedComparison struct {
	// Problems says which side's lock could not be read, and why. When
	// either side has a problem, Platforms is empty: there is nothing to
	// compare with.
	Problems LockProblems `json:"problems"`
	// Platforms holds one entry per environment and platform that either
	// lock holds, ordered by environment (the default environment first,
	// then by name) and platform. With the platform parameter, only that
	// platform's entries: empty when neither lock holds it.
	Platforms []PlatformChanges `json:"platforms"`
}

// LockProblems names the lock problem of each side, null for a side whose
// lock was read.
type LockProblems struct {
	Base *LockProblem `json:"base" extensions:"x-nullable"`
	To   *LockProblem `json:"to" extensions:"x-nullable"`
}

// LockProblem says why a side's pixi.lock could not be read. It never
// refuses a comparison: the requested part is still compared.
type LockProblem struct {
	Code string `json:"code" enums:"missing_lock,invalid_lock,unsupported_lock_version" example:"unsupported_lock_version"`
	// Message says what is wrong, for a person.
	Message string `json:"message" example:"unsupported pixi.lock version 5: nebi reads versions 6 and 7"`
	// LockVersion and SupportedLockVersions are set for
	// unsupported_lock_version: the format of the file and the formats
	// nebi reads.
	LockVersion           int   `json:"lock_version,omitempty" example:"5"`
	SupportedLockVersions []int `json:"supported_lock_versions,omitempty" example:"6,7"`
}

// PlatformChanges compares the resolved packages of one environment on one
// platform. For an environment or platform that only one side's lock holds
// (status added or removed) the lists are empty and the counts and sizes
// are 0: it is reported without a package list.
type PlatformChanges struct {
	Environment string `json:"environment" example:"default"`
	Platform    string `json:"platform" example:"linux-64"`
	Status      string `json:"status" enums:"both,added,removed" example:"both"`
	// Added and Removed are the packages only one side has, sorted as the
	// packages of GET /projects/{id}/versions/{version}/packages are. A
	// package is matched by its kind and its normalized name.
	Added   []ResolvedPackage `json:"added"`
	Removed []ResolvedPackage `json:"removed"`
	// Changed are the packages both sides have with another version or
	// build, sorted by the "to" side's package.
	Changed []ResolvedChange `json:"changed"`
	// Counts counts the packages added, removed, changed and unchanged. A
	// package with the same version and build on both sides is unchanged.
	Counts ChangeCounts `json:"counts"`
	// DownloadSizeChange is how many more bytes the "to" side downloads
	// than the base, negative when it downloads fewer: the sizes of the
	// added packages, less those of the removed packages, plus the change
	// in size of each changed package whose size both locks record.
	DownloadSizeChange int64 `json:"download_size_change" example:"1048576"`
	// UnknownSizes counts the added, removed and changed packages left out
	// of DownloadSizeChange because a lock records no size for them (PyPI
	// packages, and the odd conda package).
	UnknownSizes int `json:"unknown_sizes" example:"1"`
	// DownloadSizeChangeIsLowerBound is true when UnknownSizes is not 0 and
	// every package it counts was added: the real change can then only be
	// larger, and a screen words the number "at least". When a removed or
	// changed package is left out it is false, and a screen says what
	// DownloadSizeChange does not count instead.
	DownloadSizeChangeIsLowerBound bool `json:"download_size_change_is_lower_bound" example:"true"`
}

// ResolvedChange is a resolved package that both sides have with another
// version or build.
type ResolvedChange struct {
	Name string `json:"name" example:"numpy"`
	Kind string `json:"kind" enums:"conda,pypi" example:"conda"`
	// Base and To are the package as each lock records it.
	Base ResolvedPackage `json:"base"`
	To   ResolvedPackage `json:"to"`
	// BuildOnly is true when the version is the same and only the build
	// changed.
	BuildOnly bool `json:"build_only" example:"false"`
}
