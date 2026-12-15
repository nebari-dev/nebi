package apiconv

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// VersionSpec reads the environment specification of a version from its
// pixi.toml (artifact.ParseManifest) and returns it as the body of GET
// /projects/{id}/versions/{version}/spec. A pixi.toml that cannot be read
// returns an error that wraps artifact.ErrInvalid and names the version.
//
// The server and the CLI both call it, so a version's specification, and
// the error for one that cannot be read, are the same on both.
func VersionSpec(f *sdkserver.VersionFiles) (api.VersionSpec, error) {
	m, err := artifact.ParseManifest(f.Manifest)
	if err != nil {
		return api.VersionSpec{}, fmt.Errorf("pixi.toml of version %s: %w", local.ShortID(f.VersionID), err)
	}
	out := api.VersionSpec{
		VersionID: f.VersionID, Name: m.Name, Description: m.Description,
		Platforms:    nonNilStrings(m.Platforms),
		Channels:     make([]api.SpecChannel, len(m.Channels)),
		Dependencies: make([]api.RequestedPackage, len(m.Dependencies)),
		UnreadTables: nonNilStrings(m.UnreadTables),
	}
	for i, c := range m.Channels {
		out.Channels[i] = api.SpecChannel{Name: c.Name, Priority: c.Priority}
	}
	for i, r := range m.Dependencies {
		out.Dependencies[i] = requestedPackage(r)
	}
	return out, nil
}

// requestedPackage is a requested package of a pixi.toml as the client API
// returns it.
func requestedPackage(r artifact.Requirement) api.RequestedPackage {
	out := api.RequestedPackage{
		Name: r.Name, Kind: string(r.Kind), Version: r.Version, Build: r.Build, Channel: r.Channel,
		Extras: r.Extras, Index: r.Index, Other: r.Other, Spec: r.Spec,
	}
	if s := r.Source; s != nil {
		out.Source = &api.PackageSource{
			Kind: string(s.Kind), Location: s.Location, Branch: s.Branch, Tag: s.Tag, Rev: s.Rev,
			Subdirectory: s.Subdirectory, Editable: s.Editable,
		}
	}
	return out
}

// VersionPackages reads the resolved packages of a version from its
// pixi.lock (artifact.ReadLock) and returns them as the body of GET
// /projects/{id}/versions/{version}/packages. A non-empty platform keeps
// that platform only.
//
// A lock in a format nebi does not read returns an error that wraps an
// *artifact.LockVersionError, a lock that cannot be read (an empty one
// too) one that wraps artifact.ErrInvalidLock, and a platform the lock
// does not hold one that wraps local.ErrNotFound and names the platforms
// it holds. None is ever answered as an empty package list.
//
// The server and the CLI both call it, as they do VersionSpec.
func VersionPackages(f *sdkserver.VersionFiles, platform string) (api.VersionPackages, error) {
	short := local.ShortID(f.VersionID)
	lock, err := artifact.ReadLock(f.Lock, platform)
	if err != nil {
		return api.VersionPackages{}, fmt.Errorf("pixi.lock of version %s: %w", short, err)
	}
	if platform != "" && !slices.Contains(lock.Platforms, platform) {
		return api.VersionPackages{}, fmt.Errorf("%w: the pixi.lock of version %s has no platform %q; it has %s",
			local.ErrNotFound, short, platform, platformList(lock.Platforms))
	}
	out := api.VersionPackages{
		VersionID: f.VersionID, LockVersion: lock.Version,
		Environments: nonNilStrings(lock.Environments),
		Platforms:    nonNilStrings(lock.Platforms),
		Packages:     make([]api.PlatformPackages, len(lock.Packages)),
	}
	for i, pp := range lock.Packages {
		pkgs := make([]api.ResolvedPackage, len(pp.Packages))
		for j, p := range pp.Packages {
			pkgs[j] = resolvedPackage(p)
		}
		out.Packages[i] = api.PlatformPackages{
			Environment: pp.Environment, Platform: pp.Platform, Packages: pkgs,
			DownloadSize: pp.DownloadSize, UnknownSizes: pp.UnknownSizes,
			DownloadSizeIsLowerBound: pp.SizeIsLowerBound(),
		}
	}
	return out, nil
}

// resolvedPackage is a resolved package of a pixi.lock as the client API
// returns it.
func resolvedPackage(p artifact.ResolvedPackage) api.ResolvedPackage {
	return api.ResolvedPackage{
		Name: p.Name, Version: p.Version, Build: p.Build, Kind: string(p.Kind),
		Channel: p.Channel, Index: p.Index, Location: p.Location, Size: p.Size,
	}
}

// VersionArchiveName is the file name of a version's download archive,
// "<project>-<short version ID>.zip" (artifact.ArchiveName).
func VersionArchiveName(f *sdkserver.VersionFiles) string {
	return artifact.ArchiveName(f.ProjectName, f.VersionID)
}

func platformList(platforms []string) string {
	if len(platforms) == 0 {
		return "none"
	}
	return strings.Join(platforms, ", ")
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
