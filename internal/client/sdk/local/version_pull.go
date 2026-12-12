package local

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"gorm.io/gorm"
)

// PulledVersion is a version made on another machine, with the identity it
// was given there: its ID, base, author, description and creation time, as
// a server holds them. A pull records it as it is, and so do the import
// of a server project's line and a rebase (see RecordPulledVersion,
// ImportRequest.FetchLine and RebaseVersions).
type PulledVersion struct {
	// ID is the version hash the machine that made the version computed.
	// It is checked against the fields below, not trusted.
	ID string
	// BaseVersionID is the version it is based on; nil for the first
	// version of a line.
	BaseVersionID *string
	// EnvironmentSpecification is its pixi.toml and pixi.lock, both
	// required.
	EnvironmentSpecification
	// ContentHash, when set, is the content hash the source reports. It
	// must match the hash of the files, which is what is stored. Empty
	// means the source reported none.
	ContentHash string
	Author      string
	Description string
	// CreatedAt is the creation time the version was given. Only its Unix
	// microseconds count, as in its ID: it is stored in UTC at microsecond
	// precision.
	CreatedAt time.Time
}

// RecordPulledVersion records a version pulled from a server, with the ID,
// base, author, description and creation time it was given, and origin
// pulled. It is how sdk/server writes a pulled version, so that this
// package stays the only code that writes client_project_versions.
//
// Each call is one transaction, under the lock every version write holds
// (see versionTx). A pull records its versions oldest first, one call each,
// so a pull that stops part way leaves a chain that is still valid. then,
// when set, runs in the same transaction after the version is inserted,
// with the version as stored, so what it writes (such as emptying the
// files of the server's copy of the line) is committed with the version or
// not at all; an error from it undoes the record. It reads and writes
// through tx only: a write through another connection would wait for tx to
// end. It runs under the locks the service holds for the write (on the
// path outside a job, also the lock every job submission holds, as
// WhenIdle's fn does), so it must not call a method of this Service that
// writes a version, a tag or a project row, submits a job or calls
// WhenIdle: that method would wait for those locks and never return.
//
// The version is checked, and nothing is recorded, when:
//   - its ID does not hash from its base, files, author and creation time
//     (artifact.VersionID), or ContentHash is set and does not match its
//     files: ErrVersionIDMismatch;
//   - it is not based on the project's latest version at the moment it is
//     recorded: ErrBaseNotLatest. A version with no base is the first
//     version of a line, and only a project with no versions takes it; a
//     project with no versions takes nothing else, since its base would be
//     missing. A pull can only make the chain longer;
//   - it lacks a pixi.toml (ErrInvalidManifest) or a pixi.lock
//     (ErrInvalidRequest), or the project does not exist (ErrNotFound).
//
// It writes no file, submits no job and contacts nothing. Outside a job it
// is refused with a *BusyError while a job of the project is pending or
// running, so it never records under a running install; from the body of
// the project's running job, such as a pull job, it goes through (see
// exclusiveVersionTx). The import of a server project's line does not call
// it: ImportProject's FetchLine is given a record function of its own (see
// recordLine).
func (s *Service) RecordPulledVersion(ctx context.Context, projectID uuid.UUID, pv PulledVersion, then func(tx *gorm.DB, v *ProjectVersion) error) (*ProjectVersion, error) {
	var out *ProjectVersion
	err := s.exclusiveVersionTx(ctx, projectID, func(tx *gorm.DB) error {
		v, err := recordPulled(tx, projectID, pv)
		if err != nil {
			return err
		}
		if then != nil {
			if err := then(tx, v); err != nil {
				return err
			}
		}
		out = v
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// recordPulled checks pv (see checkPulled) and inserts it in tx on the
// project's latest version, with origin pulled and no tags. It is the
// second of the two writers of client_project_versions (see recordVersion),
// for RecordPulledVersion and the import of a line (recordLine). Call it
// inside versionTx.
func recordPulled(tx *gorm.DB, projectID uuid.UUID, pv PulledVersion) (*ProjectVersion, error) {
	if err := checkPulled(pv); err != nil {
		return nil, err
	}
	if err := checkProjectExists(tx, projectID); err != nil {
		return nil, err
	}
	// Read in the transaction that inserts, so it is the latest version at
	// the moment of the write.
	latest, err := latestVersion(tx, projectID, "id")
	if err != nil {
		return nil, err
	}
	switch {
	case latest == nil && pv.BaseVersionID != nil:
		return nil, fmt.Errorf("%w: version %s is based on %s, and the project has no versions",
			ErrBaseNotLatest, ShortID(pv.ID), ShortID(*pv.BaseVersionID))
	case latest != nil && (pv.BaseVersionID == nil || *pv.BaseVersionID != latest.ID):
		return nil, fmt.Errorf("%w: version %s is based on %s, and the latest version is %s",
			ErrBaseNotLatest, ShortID(pv.ID), baseName(pv.BaseVersionID), ShortID(latest.ID))
	}
	v := &ProjectVersion{
		ID:                       pv.ID,
		ProjectID:                projectID,
		BaseVersionID:            pv.BaseVersionID,
		EnvironmentSpecification: pv.EnvironmentSpecification,
		ContentHash:              pv.Hash(),
		Origin:                   OriginPulled,
		Author:                   pv.Author,
		Description:              pv.Description,
		CreatedAt:                pv.CreatedAt.UTC().Truncate(time.Microsecond),
	}
	if err := insertVersion(tx, v, nil); err != nil {
		return nil, err
	}
	return v, nil
}

// checkPulled checks what a pulled version carries against itself: both
// files are there, its ID is the hash of its fields, and a content hash it
// carries is the hash of its files.
func checkPulled(pv PulledVersion) error {
	if err := checkComplete(pv.EnvironmentSpecification); err != nil {
		return fmt.Errorf("version %s: %w", ShortID(pv.ID), err)
	}
	if err := checkVersionText(pv.Author, pv.Description); err != nil {
		return fmt.Errorf("version %s: %w", ShortID(pv.ID), err)
	}
	want := artifact.VersionID(artifact.VersionInputs{
		Base:      pv.BaseVersionID,
		Manifest:  pv.Manifest,
		Lock:      pv.Lock,
		Author:    pv.Author,
		CreatedAt: pv.CreatedAt,
	})
	if pv.ID != want {
		return fmt.Errorf("%w: version %s: its base, files, author and creation time hash to %s", ErrVersionIDMismatch, ShortID(pv.ID), ShortID(want))
	}
	if pv.ContentHash != "" && pv.ContentHash != pv.Hash() {
		return fmt.Errorf("%w: version %s: its files do not have the content hash %s", ErrVersionIDMismatch, ShortID(pv.ID), ShortID(pv.ContentHash))
	}
	return nil
}

// baseName names a base version in a message.
func baseName(base *string) string {
	if base == nil {
		return "no version"
	}
	return ShortID(*base)
}
