package api

// Codes of the errors of a version's environment specification, resolved
// packages and download archive (GET /projects/{id}/versions/{version}/spec,
// /packages and /archive). A pixi.toml that cannot be read, which a version
// recorded before the bounds of today's parser can hold, is
// CodeInvalidManifest. A platform that the version's pixi.lock does not
// hold is CodeNotFound.
const (
	// CodeInvalidLock: the version's pixi.lock cannot be read: it is empty,
	// is not one YAML document, or does not have the layout of its format.
	CodeInvalidLock = "invalid_lock"
	// CodeUnsupportedLockVersion: the version's pixi.lock is in a format
	// nebi does not read. Details: lock_version, the format of the file,
	// and supported_lock_versions, the formats nebi reads. Its packages are
	// never answered as an empty list.
	CodeUnsupportedLockVersion = "unsupported_lock_version"
	// CodeFilesNotFetched: the version is on the server only, and no
	// refresh has fetched its pixi.toml and pixi.lock into this machine's
	// copy of the server's line yet. Refresh the project and ask again:
	// reading a version's files never contacts the server.
	CodeFilesNotFetched = "files_not_fetched"
)

// HeaderVersionID is the response header of GET
// /projects/{id}/versions/{version}/archive that holds the full ID of the
// version the archive is of.
const HeaderVersionID = "Nebi-Version-Id"

// VersionSpec is the body of GET /projects/{id}/versions/{version}/spec: a
// version's environment specification, read from its pixi.toml. The lists
// are never null.
type VersionSpec struct {
	// VersionID is the full ID of the version the specification is of.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Name and Description are [workspace].name and description of the
	// pixi.toml (or of its legacy [project] table), empty when it has
	// none. They are not the project's name and the version's description.
	Name        string `json:"name" example:"demo"`
	Description string `json:"description" example:""`
	// Platforms are the workspace platforms, in the order written. A
	// platform written as a table has the name pixi gives it, such as
	// linux-64-cuda-12.
	Platforms []string `json:"platforms" example:"linux-64,osx-arm64"`
	// Channels are the workspace channels, in the order written.
	Channels []SpecChannel `json:"channels"`
	// Dependencies are the requested packages of the default feature, the
	// top-level [dependencies] (conda) and [pypi-dependencies] tables:
	// conda packages first, then PyPI packages, each in the order pixi.toml
	// lists them. Packages of other features and per-platform packages are
	// not here: unread_tables names them.
	Dependencies []RequestedPackage `json:"dependencies"`
	// UnreadTables names, as sorted dotted TOML paths, what the
	// specification leaves out, such as other features, per-platform
	// dependencies or tasks, so a screen can say what it does not show.
	UnreadTables []string `json:"unread_tables" example:"feature.test,tasks"`
}

// SpecChannel is one workspace channel.
type SpecChannel struct {
	// Name is the channel as written: a name or a URL.
	Name string `json:"name" example:"conda-forge"`
	// Priority is set for a channel written as a table with a priority.
	Priority *int64 `json:"priority,omitempty" example:"1"`
}

// RequestedPackage is one requested package of the default feature.
type RequestedPackage struct {
	// Name is the package name as written.
	Name string `json:"name" example:"numpy"`
	Kind string `json:"kind" enums:"conda,pypi" example:"conda"`
	// Version is the version constraint as written. It is "*" for any
	// version, and empty for a package from a path, a git repository or a
	// URL that gives none.
	Version string `json:"version" example:">=2"`
	// Build and Channel are a conda package's build string and the channel
	// it must come from.
	Build   string `json:"build,omitempty" example:""`
	Channel string `json:"channel,omitempty" example:""`
	// Extras are the PyPI extras selected, in the order written.
	Extras []string `json:"extras,omitempty"`
	// Index is the index a PyPI package must come from.
	Index  string         `json:"index,omitempty" example:""`
	Source *PackageSource `json:"source,omitempty"`
	// Other holds the keys of a table entry that have no field here, as key
	// to value: a string as written, any other value in JSON.
	Other map[string]string `json:"other,omitempty"`
	// Spec is the entry on one line without its name, as the CLI shows it:
	// the version (left out when it is "*" or empty), then the source and
	// the other settings. Empty for a package of any version with no other
	// settings.
	Spec string `json:"spec" example:">=2"`
}

// PackageSource is where a requested package from a local path, a git
// repository or a URL is.
type PackageSource struct {
	Kind string `json:"kind" enums:"path,git,url" example:"git"`
	// Location is the path, repository URL or URL, as written.
	Location     string `json:"location" example:"https://github.com/org/pkg.git"`
	Branch       string `json:"branch,omitempty" example:"main"`
	Tag          string `json:"tag,omitempty" example:""`
	Rev          string `json:"rev,omitempty" example:""`
	Subdirectory string `json:"subdirectory,omitempty" example:""`
	// Editable is PyPI's editable = true, for a path.
	Editable bool `json:"editable,omitempty" example:"false"`
}

// VersionPackages is the body of GET
// /projects/{id}/versions/{version}/packages: the resolved packages of a
// version, read from its pixi.lock. Nothing is solved or fetched. The
// lists are never null.
type VersionPackages struct {
	// VersionID is the full ID of the version the packages are of.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// LockVersion is the format of the pixi.lock, its version: field.
	LockVersion int `json:"lock_version" example:"6"`
	// Environments and Platforms list every environment and platform of
	// the lock, whatever the platform filter: the default environment
	// first, then by name, and platforms by name.
	Environments []string `json:"environments" example:"default,test"`
	Platforms    []string `json:"platforms" example:"linux-64,osx-arm64"`
	// Packages holds one entry per environment and platform, or per
	// environment on the platform asked for, ordered by environment and
	// platform.
	Packages []PlatformPackages `json:"packages"`
}

// PlatformPackages are the resolved packages of one environment on one
// platform.
type PlatformPackages struct {
	Environment string `json:"environment" example:"default"`
	Platform    string `json:"platform" example:"linux-64"`
	// Packages are sorted by name, then conda before PyPI, then version,
	// build and location.
	Packages []ResolvedPackage `json:"packages"`
	// DownloadSize is the sum, in bytes, of the sizes the lock records.
	DownloadSize int64 `json:"download_size" example:"52428800"`
	// UnknownSizes counts the packages whose size the lock does not
	// record: PyPI packages, and the odd conda package.
	UnknownSizes int `json:"unknown_sizes" example:"2"`
	// DownloadSizeIsLowerBound is true when UnknownSizes is not 0: the
	// real download is larger than DownloadSize, and a screen must say so.
	DownloadSizeIsLowerBound bool `json:"download_size_is_lower_bound" example:"true"`
}

// ResolvedPackage is one package of an environment on a platform, as the
// lock records it.
type ResolvedPackage struct {
	Name string `json:"name" example:"numpy"`
	// Version is empty when the lock records none, as for a PyPI package
	// built from a local path.
	Version string `json:"version" example:"2.1.3"`
	Build   string `json:"build,omitempty" example:"py312h58c1407_0"`
	Kind    string `json:"kind" enums:"conda,pypi" example:"conda"`
	// Channel is the URL of the conda channel the package was resolved
	// from. Empty for a conda package built from source.
	Channel string `json:"channel,omitempty" example:"https://conda.anaconda.org/conda-forge/"`
	// Index is the URL of the PyPI index a PyPI package was resolved from,
	// when the lock gives it. Empty for a package from git or a path.
	Index string `json:"index,omitempty" example:""`
	// Location is the URL, path or git reference the lock records.
	Location string `json:"location" example:"https://conda.anaconda.org/conda-forge/linux-64/numpy-2.1.3-py312h58c1407_0.conda"`
	// Size is the download size in bytes, null when the lock records none.
	// It is never 0 for an unknown size.
	Size *int64 `json:"size" example:"8388608" extensions:"x-nullable"`
}
