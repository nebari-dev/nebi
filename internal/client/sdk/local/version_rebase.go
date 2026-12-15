package local

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RebaseRequest moves the chain of a project's unpushed versions onto the
// server's latest version, after recording the server's versions that are
// not on this machine. Nothing in it is trusted: RebaseVersions checks it
// against the project's versions and refuses it, changing nothing, when it
// does not match.
type RebaseRequest struct {
	ProjectID uuid.UUID
	// ServerVersions are the versions of the server's line that are not on
	// this machine, oldest first. The first is based on the last version
	// both sides have (the base of Unpushed[0]), or has no base when the
	// project shares no version with the server, and each later one on the
	// one before it. Each is recorded as a pulled version and passes the
	// same checks (see RecordPulledVersion). It may be empty: rebasing onto
	// the version the chain is already on dates the chain again, as for a
	// version whose creation time the server refused.
	ServerVersions []PulledVersion
	// Unpushed are the IDs of the versions to move, oldest first: the
	// head of the project's chain, from the version based on the last
	// version both sides have up to the latest version. It is not empty.
	Unpushed []string
	// Onto is the version to move the chain onto: the last of
	// ServerVersions, or the base of Unpushed[0] when ServerVersions is
	// empty. Empty means no version, which only a project that shares no
	// version with the server and is sent no server version has.
	Onto string
	// Then, when set, runs in the rebase's transaction after its last step,
	// with each moved version's old and new ID, so the caller can check in
	// the same transaction that what it read before is still so (such as
	// sdk/server checking that its copy of the server's line still holds
	// ServerVersions): an error from it undoes the whole rebase. Like a
	// VersionHook, it reads and writes through tx only and must not call a
	// method of this Service that writes or submits a job.
	Then func(tx *gorm.DB, moved []RebasedVersion) error
}

// RebasedVersion is one version a rebase moved: its ID before and after.
type RebasedVersion struct {
	OldID string `json:"old_id"`
	NewID string `json:"new_id"`
}

// RebaseVersions records the server's versions that are not on this
// machine and moves the chain of unpushed versions onto the last of them,
// in one transaction, and returns each moved version's old ID with its new
// ID, in the order of the chain, oldest first.
//
// In that transaction it:
//  1. checks the request against the project's versions: Unpushed must be
//     the head of the chain in order, ServerVersions must chain from the
//     version Unpushed[0] is based on and not be on this machine, and Onto
//     must be where they end; otherwise it refuses with ErrRebaseMismatch.
//     Each server version is checked as a pulled one, and one whose ID
//     does not match is refused with ErrVersionIDMismatch;
//  2. deletes the tags of the unpushed versions and their rows, first,
//     because no two versions of a project may share a base;
//  3. records the server's versions as pulled versions, oldest first;
//  4. records each unpushed version again on the latest version, in the
//     order of the chain, with the same files, author, description and
//     origin and a creation time from the clock at the rebase. The new ID
//     follows from the new base and time. The creation times order
//     nothing, so they need not be later than the server's;
//  5. puts the tags back on the new IDs, and moves every project pointer
//     that names an old ID (InstalledVersionID, LastInstalledVersionID,
//     InstallingVersionID, WorkingCopyVersionID, PassedOverVersionID) to
//     the new one;
//  6. runs Options.VersionHooks with each pair of old and new ID, in the
//     order of the chain, and then req.Then.
//
// When any step fails, nothing is committed and the project is exactly as
// it was. When it commits, the project's versions are one chain again. It
// writes no file, so the project directory and an installed environment
// stay as they are, and it contacts nothing: the server's versions come
// with their files. It submits no job. Outside a job it is refused with a
// *BusyError while a job of the project is pending or running; from the
// body of the project's running job, such as a rebase job, it goes through
// (see exclusiveVersionTx). It returns ErrInvalidRequest when Unpushed is
// empty and ErrNotFound for an unknown project.
func (s *Service) RebaseVersions(ctx context.Context, req RebaseRequest) ([]RebasedVersion, error) {
	if len(req.Unpushed) == 0 {
		return nil, fmt.Errorf("%w: a rebase needs the versions to move", ErrInvalidRequest)
	}
	var out []RebasedVersion
	err := s.exclusiveVersionTx(ctx, req.ProjectID, func(tx *gorm.DB) error {
		var err error
		out, err = s.rebase(tx, req)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// projectPointers are the columns of a project row that name a version.
var projectPointers = []string{"installed_version_id", "last_installed_version_id", "installing_version_id", "working_copy_version_id", "passed_over_version_id"}

// rebase is RebaseVersions' transaction.
func (s *Service) rebase(tx *gorm.DB, req RebaseRequest) ([]RebasedVersion, error) {
	p, err := projectIn(tx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	old, err := checkRebase(tx, p, req)
	if err != nil {
		return nil, err
	}

	var tags []ProjectTag
	if err := tx.Where("project_id = ? AND version_id IN ?", p.ID, req.Unpushed).Find(&tags).Error; err != nil {
		return nil, fmt.Errorf("reading the tags of the versions to move: %w", err)
	}
	if err := tx.Where("project_id = ? AND version_id IN ?", p.ID, req.Unpushed).Delete(&ProjectTag{}).Error; err != nil {
		return nil, fmt.Errorf("deleting the tags of the versions to move: %w", err)
	}
	if err := tx.Where("project_id = ? AND id IN ?", p.ID, req.Unpushed).Delete(&ProjectVersion{}).Error; err != nil {
		return nil, fmt.Errorf("deleting the versions to move: %w", err)
	}

	for _, sv := range req.ServerVersions {
		if _, err := recordPulled(tx, p.ID, sv); err != nil {
			return nil, fmt.Errorf("recording server version %s: %w", ShortID(sv.ID), err)
		}
	}
	moved := make([]RebasedVersion, len(old))
	newID := make(map[string]string, len(old))
	for i, v := range old {
		nv, err := s.recordVersion(tx, recordVersionRequest{
			ProjectID:                p.ID,
			EnvironmentSpecification: v.EnvironmentSpecification,
			Origin:                   v.Origin,
			Author:                   v.Author,
			Description:              v.Description,
		})
		if err != nil {
			return nil, fmt.Errorf("recording version %s again: %w", ShortID(v.ID), err)
		}
		moved[i] = RebasedVersion{OldID: v.ID, NewID: nv.ID}
		newID[v.ID] = nv.ID
	}

	for _, t := range tags {
		t.VersionID = newID[t.VersionID]
		if err := tx.Create(&t).Error; err != nil {
			return nil, fmt.Errorf("moving tag %q: %w", t.Name, err)
		}
	}
	for _, m := range moved {
		for _, col := range projectPointers {
			if err := tx.Model(&Project{}).Where("id = ? AND "+col+" = ?", p.ID, m.OldID).Update(col, m.NewID).Error; err != nil {
				return nil, fmt.Errorf("moving %s: %w", col, err)
			}
		}
	}
	for _, m := range moved {
		for _, hook := range s.versionHooks {
			if err := hook(tx, p.ID, m.OldID, m.NewID); err != nil {
				return nil, err
			}
		}
	}
	if req.Then != nil {
		if err := req.Then(tx, moved); err != nil {
			return nil, err
		}
	}
	return moved, nil
}

// checkRebase checks req against the versions of p and returns the
// versions to move, whole, oldest first. See RebaseVersions, step 1.
func checkRebase(tx *gorm.DB, p *Project, req RebaseRequest) ([]*ProjectVersion, error) {
	chain, err := versionChain(tx, p.ID, "id", "base_version_id") // newest first
	if err != nil {
		return nil, err
	}
	n := len(req.Unpushed)
	if n > len(chain) {
		return nil, fmt.Errorf("%w: %d versions to move, and project %s has %d", ErrRebaseMismatch, n, p.Name, len(chain))
	}
	for i, id := range req.Unpushed {
		if head := chain[n-1-i].ID; head != id {
			return nil, fmt.Errorf("%w: the versions to move must be the newest %d versions of project %s, oldest first; version %d is %s, not %s",
				ErrRebaseMismatch, n, p.Name, i+1, ShortID(head), ShortID(id))
		}
	}
	shared := chain[n-1].BaseVersionID

	here := make(map[string]bool, len(chain))
	for _, v := range chain {
		here[v.ID] = true
	}
	prev := shared
	for _, sv := range req.ServerVersions {
		if err := checkPulled(sv); err != nil {
			return nil, err
		}
		if !sameVersion(sv.BaseVersionID, prev) {
			return nil, fmt.Errorf("%w: server version %s is based on %s, not on %s",
				ErrRebaseMismatch, ShortID(sv.ID), baseName(sv.BaseVersionID), baseName(prev))
		}
		if here[sv.ID] {
			return nil, fmt.Errorf("%w: server version %s is already on this machine", ErrRebaseMismatch, ShortID(sv.ID))
		}
		prev = &sv.ID
	}
	onto := ""
	if prev != nil {
		onto = *prev
	}
	if req.Onto != onto {
		named := &req.Onto
		if req.Onto == "" {
			named = nil
		}
		return nil, fmt.Errorf("%w: the chain would move onto %s, not %s", ErrRebaseMismatch, baseName(prev), baseName(named))
	}

	old := make([]*ProjectVersion, n)
	for i, id := range req.Unpushed {
		if old[i], err = versionByID(tx, p.ID, id); err != nil {
			return nil, err
		}
	}
	return old, nil
}

// sameVersion reports whether two optional version IDs are the same.
func sameVersion(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
