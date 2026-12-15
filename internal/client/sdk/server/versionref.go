package server

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// ErrVersionServerOnly: a version reference names a version that is on the
// server only, and the operation needs it on this machine, as an install,
// a delete, a tag or a publish does. A pull brings it here. It is returned
// as a *VersionServerOnlyError.
var ErrVersionServerOnly = errors.New("the version is on the server only")

// VersionServerOnlyError is ErrVersionServerOnly with the version.
type VersionServerOnlyError struct {
	// VersionID is the version's full ID.
	VersionID string
}

// Error names the version and says to pull it.
func (e *VersionServerOnlyError) Error() string {
	return fmt.Sprintf("%v: version %s is not on this machine; pull it first", ErrVersionServerOnly, local.ShortID(e.VersionID))
}

// Unwrap makes errors.Is(err, ErrVersionServerOnly) true.
func (e *VersionServerOnlyError) Unwrap() error { return ErrVersionServerOnly }

// GetVersion returns the row of ListVersions for the version of the
// project that ref names, with its sync state. It never contacts the
// server.
//
// On a project with no link on the connected server, ref names a version
// of this machine as local.Service.GetVersion resolves it, with the same
// errors, and the row has no sync state. On a linked project ref is
// resolved as GetVersionFiles resolves it, among the versions here and the
// versions of the copy of the server's line: "latest" is this machine's
// latest version, then a tag here, a tag on the server, a full version ID,
// and a unique prefix of one of either. So a version that is on the server
// only is named like any other, and its row has no Version and the state
// SyncServerOnly.
func (s *Service) GetVersion(ctx context.Context, projectID uuid.UUID, ref string) (*VersionSync, error) {
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if v.link == nil {
		pv, err := s.local.GetVersion(ctx, projectID, ref)
		if err != nil {
			return nil, err
		}
		return &VersionSync{Version: pv, ServerTags: []string{}, ServerPublications: []ServerPublication{}}, nil
	}
	id, err := resolveReadRef(v, ref)
	if err != nil {
		return nil, err
	}
	for _, row := range v.rows() {
		if row.id() == id {
			return &row, nil
		}
	}
	return nil, fmt.Errorf("%w: no tag or version %q here or on the server", local.ErrNotFound, ref)
}

// CheckHere returns a *VersionServerOnlyError when ref names a version of
// the project that is on the server only, and nil otherwise, also when ref
// names no version at all: the caller's own error says that. It is for an
// operation that takes a full version ID, needs the version on this
// machine and was refused with local.ErrNotFound, so the caller can say
// why and how to get the version; an operation that takes any reference
// resolves it with ResolveHere instead. It never contacts the server.
func (s *Service) CheckHere(ctx context.Context, projectID uuid.UUID, ref string) error {
	row, err := s.GetVersion(ctx, projectID, ref)
	if err != nil || row.Version != nil {
		return nil
	}
	return &VersionServerOnlyError{VersionID: row.Server.ID}
}

// ResolveHere returns the full ID of the version of the project that ref
// names, resolved as GetVersion resolves it, among the versions here and
// those of the copy of the server's line, with GetVersion's errors, and a
// *VersionServerOnlyError when that version is on the server only. An
// operation that needs the version on this machine resolves its reference
// with it and works on the ID, so a reference names the same version
// there as in GetVersion: a prefix of one version here and one on the
// server only is ambiguous, never the one here. It never contacts the
// server.
func (s *Service) ResolveHere(ctx context.Context, projectID uuid.UUID, ref string) (string, error) {
	row, err := s.GetVersion(ctx, projectID, ref)
	if err != nil {
		return "", err
	}
	if row.Version == nil {
		return "", &VersionServerOnlyError{VersionID: row.Server.ID}
	}
	return row.Version.ID, nil
}

// ProjectState returns the state of the project relative to the connected
// server, as GetSync does, without the rest of GetSync: no diff is
// computed, so a list of projects reads it cheaply. It never contacts the
// server. It returns local.ErrNotFound for an unknown project.
func (s *Service) ProjectState(ctx context.Context, projectID uuid.UUID) (ProjectState, error) {
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return "", err
	}
	return v.projectState(), nil
}

// ProjectStatus is what a list of projects shows of a project's place
// relative to the connected server.
type ProjectStatus struct {
	State ProjectState
	// TagConflict is true when a tag of the project is in the conflict
	// state: changed here and on the server, to different versions, since
	// the two last agreed (TagConflict). A tag changed only here is not a
	// conflict.
	TagConflict bool
}

// ProjectStatus returns the project's state, as ProjectState does, and
// whether one of its tags conflicts with the server, both from one read of
// this machine's copy of the server's line
// (https://github.com/nebari-dev/nebi/issues/740 backend change 3). It never
// contacts the server. It returns local.ErrNotFound for an unknown project.
func (s *Service) ProjectStatus(ctx context.Context, projectID uuid.UUID) (ProjectStatus, error) {
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return ProjectStatus{}, err
	}
	conflict := slices.ContainsFunc(v.tagStates(), func(t TagSync) bool { return t.State == TagConflict })
	return ProjectStatus{State: v.projectState(), TagConflict: conflict}, nil
}
