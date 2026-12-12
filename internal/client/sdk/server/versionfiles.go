package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// ErrFilesNotFetched: the version is on the server only, and no refresh
// has fetched its pixi.toml and pixi.lock into the copy of the server's
// line yet. A refresh fetches them; reading them never contacts the
// server.
var ErrFilesNotFetched = errors.New("the version's files have not been fetched from the server yet")

// VersionFiles is a version's pixi.toml and pixi.lock, wherever this
// machine keeps them: in the version's row, or, for a version that is on
// the server only, in the copy of the server's line
// (https://github.com/nebari-dev/nebi/issues/733, "Rows that need no
// server"). The environment specification, the resolved packages and the
// download archive of a version are computed from it.
type VersionFiles struct {
	// ProjectName is the local project's name.
	ProjectName string
	// VersionID is the version's full ID.
	VersionID string
	// CreatedAt is the version's creation time.
	CreatedAt time.Time
	// Manifest and Lock are its pixi.toml and pixi.lock, as recorded.
	Manifest string
	Lock     string
	// ServerOnly is true when the version is not on this machine and the
	// files come from the copy of the server's line.
	ServerOnly bool
}

// GetVersionFiles returns the pixi.toml and pixi.lock of the version of
// the project that ref names. It never contacts the server: a version that
// is on the server only is read from the copy of the server's line, which
// a refresh keeps.
//
// On a project with no active link (no link to the connected server, or
// no connection), ref names a version of this machine as
// local.Service.GetVersion resolves it, with the same errors. On a project
// with an active link, also one the last refresh found gone or denied,
// whose copy is kept, ref is resolved among the versions on this machine
// and the versions of the copy: "latest" is this machine's latest version,
// then a tag here, a tag on the server, a full version ID, and a unique
// prefix of at least 4 characters of one of either. A server tag comes
// after a tag here of the same name: what is read is this machine's.
//
// It returns local.ErrNotFound for an unknown project or a ref that names
// no version, local.ErrAmbiguousVersion for a prefix of more than one,
// local.ErrInvalidRequest for an empty ref or a prefix that is too short,
// and ErrFilesNotFetched for a version on the server only whose files no
// refresh has fetched yet.
func (s *Service) GetVersionFiles(ctx context.Context, projectID uuid.UUID, ref string) (*VersionFiles, error) {
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return nil, err
	}
	names, err := s.local.ProjectNames(ctx, []uuid.UUID{projectID})
	if err != nil {
		return nil, err
	}
	name := names[projectID]
	if v.link == nil {
		pv, err := s.local.ResolveVersion(ctx, projectID, ref)
		if err != nil {
			return nil, err
		}
		return localFiles(name, pv), nil
	}
	id, err := resolveReadRef(v, ref)
	if err != nil {
		return nil, err
	}
	if _, ok := v.here[id]; ok {
		return s.localVersionFiles(ctx, name, projectID, id)
	}
	if _, ok := v.onServer[id]; !ok {
		return nil, fmt.Errorf("%w: no tag or version %q here or on the server", local.ErrNotFound, ref)
	}
	var sv ServerVersion
	err = s.db.WithContext(ctx).Where("link_id = ? AND id = ?", v.link.ID, id).Limit(1).Find(&sv).Error
	if err != nil {
		return nil, fmt.Errorf("reading server version %s: %w", local.ShortID(id), err)
	}
	if sv.ID == "" || sv.Manifest == "" {
		// A pull records the version here and empties its files in the
		// copy in one transaction, and a refresh can replace the line:
		// the version may be on this machine now.
		if files, err := s.localVersionFiles(ctx, name, projectID, id); !errors.Is(err, local.ErrNotFound) {
			return files, err
		}
		if sv.ID == "" {
			return nil, fmt.Errorf("%w: version %s is no longer in the copy of the server's line", local.ErrNotFound, local.ShortID(id))
		}
		return nil, fmt.Errorf("%w: version %s is on the server only; refresh the project to fetch its pixi.toml and pixi.lock", ErrFilesNotFetched, local.ShortID(id))
	}
	return &VersionFiles{
		ProjectName: name, VersionID: sv.ID, CreatedAt: sv.CreatedAt,
		Manifest: sv.Manifest, Lock: sv.Lock, ServerOnly: true,
	}, nil
}

// localVersionFiles reads the files of the version of the project with the
// full ID id from this machine.
func (s *Service) localVersionFiles(ctx context.Context, name string, projectID uuid.UUID, id string) (*VersionFiles, error) {
	pv, err := s.local.ResolveVersion(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	if pv.ID != id {
		// A tag here whose name is the full ID of another version: the
		// two cannot be told apart by name.
		return nil, fmt.Errorf("%w: %q is both a tag and a version ID; name the version by a prefix", local.ErrAmbiguousVersion, id)
	}
	return localFiles(name, pv), nil
}

func localFiles(name string, pv *local.ProjectVersion) *VersionFiles {
	return &VersionFiles{ProjectName: name, VersionID: pv.ID, CreatedAt: pv.CreatedAt, Manifest: pv.Manifest, Lock: pv.Lock}
}

// resolveReadRef returns the full ID of the version ref names among the
// versions on this machine and those of the copy of the server's line, in
// GetVersionFiles' order.
func resolveReadRef(v *syncView, ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("%w: name a version by tag or ID", local.ErrInvalidRequest)
	}
	if ref == local.LatestTag {
		if len(v.versions) == 0 {
			return "", fmt.Errorf("%w: the project has no versions on this machine", local.ErrNotFound)
		}
		return v.versions[0].ID, nil
	}
	for _, pv := range v.versions {
		if slices.Contains(pv.Tags, ref) {
			return pv.ID, nil
		}
	}
	for _, t := range v.tags {
		if t.Name == ref && t.VersionID != nil {
			return *t.VersionID, nil
		}
	}
	lower := strings.ToLower(ref)
	if !hexPattern.MatchString(lower) || len(lower) > 64 {
		return "", fmt.Errorf("%w: no tag or version %q here or on the server", local.ErrNotFound, ref)
	}
	if len(lower) < minPrefixLength {
		return "", fmt.Errorf("%w: %q is too short: use at least %d characters of a version ID", local.ErrInvalidRequest, ref, minPrefixLength)
	}
	var matches []string
	match := func(id string) {
		if strings.HasPrefix(id, lower) && !slices.Contains(matches, id) {
			matches = append(matches, id)
		}
	}
	for _, pv := range v.versions {
		match(pv.ID)
	}
	for _, sv := range v.line {
		match(sv.ID)
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: no tag or version %q here or on the server", local.ErrNotFound, ref)
	case 1:
		return matches[0], nil
	}
	return "", fmt.Errorf("%w: %q matches more than one version here or on the server; use more characters", local.ErrAmbiguousVersion, ref)
}
