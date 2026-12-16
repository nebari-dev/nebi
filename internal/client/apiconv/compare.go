package apiconv

import (
	"fmt"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// VersionComparison compares the files of two versions (artifact.Compare)
// and returns the body of GET /projects/{id}/compare: what to has that base
// does not. A non-empty platform keeps that platform's entries of the
// resolved part only; a platform that one lock does not hold is not an
// error (that side has no packages for it: the entry is added or removed),
// and one that neither holds leaves no entry.
//
// A pixi.toml that cannot be read returns an error that wraps
// artifact.ErrInvalid and names the side and the version. A pixi.lock that
// is missing, cannot be read or is in a format nebi does not read is not
// an error: it is in Resolved.Problems.
//
// The server and the CLI both call it, as they do VersionSpec, so the
// comparison is the same document on both.
func VersionComparison(base, to *sdkserver.VersionFiles, platform string) (api.VersionComparison, error) {
	c, err := artifact.Compare(
		artifact.Side{Manifest: base.Manifest, Lock: base.Lock},
		artifact.Side{Manifest: to.Manifest, Lock: to.Lock},
	)
	if err != nil {
		return api.VersionComparison{}, fmt.Errorf("comparing version %s with version %s: %w", local.ShortID(base.VersionID), local.ShortID(to.VersionID), err)
	}
	out := api.VersionComparison{
		BaseVersionID: base.VersionID,
		ToVersionID:   to.VersionID,
		Requested: api.RequestedComparison{
			Added:            requirementChanges(c.Requested.Added),
			Removed:          requirementChanges(c.Requested.Removed),
			Changed:          requirementChanges(c.Requested.Changed),
			Counts:           changeCounts(c.Requested.Counts),
			ChannelsAdded:    nonNilStrings(c.Requested.ChannelsAdded),
			ChannelsRemoved:  nonNilStrings(c.Requested.ChannelsRemoved),
			PlatformsAdded:   nonNilStrings(c.Requested.PlatformsAdded),
			PlatformsRemoved: nonNilStrings(c.Requested.PlatformsRemoved),
			OtherChanges:     c.Requested.OtherChanges,
		},
		Resolved: api.ResolvedComparison{
			Problems: api.LockProblems{
				Base: lockProblem(c.Resolved.Problems.Base),
				To:   lockProblem(c.Resolved.Problems.To),
			},
			Platforms: []api.PlatformChanges{},
		},
	}
	for _, pc := range c.Resolved.Platforms {
		if platform != "" && pc.Platform != platform {
			continue
		}
		out.Resolved.Platforms = append(out.Resolved.Platforms, platformChanges(pc))
	}
	return out, nil
}

func requirementChanges(in []artifact.RequirementChange) []api.RequirementChange {
	out := make([]api.RequirementChange, len(in))
	for i, rc := range in {
		out[i] = api.RequirementChange{Name: rc.Name, Kind: string(rc.Kind)}
		if rc.Base != nil {
			r := requestedPackage(*rc.Base)
			out[i].Base = &r
		}
		if rc.To != nil {
			r := requestedPackage(*rc.To)
			out[i].To = &r
		}
	}
	return out
}

func changeCounts(c artifact.ChangeCounts) api.ChangeCounts {
	return api.ChangeCounts{Added: c.Added, Removed: c.Removed, Changed: c.Changed, Unchanged: c.Unchanged}
}

func lockProblem(p *artifact.LockProblem) *api.LockProblem {
	if p == nil {
		return nil
	}
	return &api.LockProblem{Code: p.Code, Message: p.Message, LockVersion: p.LockVersion, SupportedLockVersions: p.SupportedLockVersions}
}

func platformChanges(pc artifact.PlatformChanges) api.PlatformChanges {
	out := api.PlatformChanges{
		Environment: pc.Environment, Platform: pc.Platform, Status: string(pc.Status),
		Added:   resolvedPackages(pc.Added),
		Removed: resolvedPackages(pc.Removed),
		Changed: make([]api.ResolvedChange, len(pc.Changed)),
		Counts:  changeCounts(pc.Counts),

		DownloadSizeChange:             pc.DownloadSizeChange,
		UnknownSizes:                   pc.UnknownSizes,
		DownloadSizeChangeIsLowerBound: pc.DownloadSizeChangeIsLowerBound,
	}
	for i, rc := range pc.Changed {
		out.Changed[i] = api.ResolvedChange{
			Name: rc.Name, Kind: string(rc.Kind),
			Base: resolvedPackage(rc.Base), To: resolvedPackage(rc.To),
			BuildOnly: rc.BuildOnly,
		}
	}
	return out
}

func resolvedPackages(in []artifact.ResolvedPackage) []api.ResolvedPackage {
	out := make([]api.ResolvedPackage, len(in))
	for i, p := range in {
		out[i] = resolvedPackage(p)
	}
	return out
}
