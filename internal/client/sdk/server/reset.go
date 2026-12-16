package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// ResetToServerRequest is what ResetToServer deletes.
type ResetToServerRequest struct {
	ProjectID uuid.UUID
	// UnpushedVersionIDs are the whole IDs of the unpushed versions the
	// caller agreed to delete, in any order: those the user was shown.
	// The job deletes exactly these: when the project's unpushed versions
	// are not exactly these when it deletes, it fails with
	// ErrConcurrentChange and deletes nothing. Empty means the caller saw
	// no unpushed version, and the job deletes none.
	UnpushedVersionIDs []string
	// ForgetPublications confirms deleting versions that are published:
	// their publication records are deleted with them, the registry keeps
	// what was published, and nebi can no longer unpublish it.
	ForgetPublications bool
}

// ResetResult is the result (jobs.Job.Result) of a reset job that
// completed.
type ResetResult struct {
	// Deleted are the IDs of the unpushed versions it deleted, newest
	// first. Never nil.
	Deleted []string `json:"deleted"`
	// Pulled are the full IDs of the server's versions it recorded here,
	// oldest first. Never nil.
	Pulled []string `json:"pulled"`
}

// ResetToServer submits a job that resets the project to the server's
// line ("take theirs", https://github.com/nebari-dev/nebi/issues/733): it
// deletes the unpushed versions the caller agreed to
// (req.UnpushedVersionIDs) and pulls the server's latest version. It is
// the only operation of this package that loses work; the UI and the CLI
// ask first, and pass the versions they listed, so a version recorded
// while the user was asked is never deleted unseen.
//
// The job refreshes the copy of the server's line, then deletes the
// unpushed versions, newest first, in one transaction, with
// local.DeleteVersions, after checking they are exactly the ones agreed
// to; the same transaction checks that no other version of the project
// is unpushed, and that none was recorded on top of them (which
// local.DeleteVersions refuses as not the head); either fails the job
// with ErrConcurrentChange, and nothing is deleted. It and then records the server's versions that are
// not on this machine from the copy, oldest first, as a pull does. The
// tags on the deleted versions go with them, but for a tag that this
// machine and the server last agreed on: the change made here went with
// its version, so the same transaction puts the tag back on the version
// both sides last agreed on (serverTagsBack). It then reads in sync, or
// changed on the server, which the pull of the reset, or any later pull,
// brings down; no push removes it from the server. Other tags that were
// changed here stay as they are, and the server's other tag changes come
// down as a pull brings them. Nothing is installed and no file is
// written: the project directory keeps its pixi.toml and pixi.lock, which
// the next install treats as unsaved changes when they are in no version.
//
// The delete is refused, and nothing changes, with local.ErrVersionInstalled
// while an unpushed version is installed or its install did not finish
// (uninstall first); with a *local.VersionPublishedError
// (local.ErrVersionPublished), from the check sdk/registry passes in, while
// an unpushed version has publication records and ForgetPublications is
// false, and only once nothing else refuses the delete; with an error that wraps local.ErrVersionOnServer when an unpushed
// version is in the copy of another link's line; and with
// local.ErrOnlyVersion when the project shares no version with the server,
// since a project keeps one version. A job that stops after the delete
// keeps it, with the tags it put back, and running it again, or any pull,
// automatic or not, pulls the rest. A job that completes reports a
// ResetResult. It also fails with the
// errors of Refresh (nothing changes) and of a pull, and with ErrNotLinked
// or local.ErrNotFound when the link or the project goes while it runs (a
// link removed before the delete commits leaves every version here).
//
// ResetToServer itself makes no network call. It returns ErrNotConnected
// and ErrAuthExpired from the connection, local.ErrNotFound for an unknown
// project, ErrNotLinked for a project with no link on the connected server,
// and a *local.BusyError (local.ErrProjectBusy) while a push, pull, rebase
// or reset of the project is pending or running. The job waits its turn
// behind the project's other jobs, such as an install.
func (s *Service) ResetToServer(ctx context.Context, req ResetToServerRequest) (*jobs.Job, error) {
	agreed := map[string]bool{}
	for _, id := range req.UnpushedVersionIDs {
		if id == "" {
			return nil, fmt.Errorf("%w: an unpushed version ID is empty", local.ErrInvalidRequest)
		}
		agreed[id] = true
	}
	url, err := s.prepareSyncJob(ctx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	return s.local.SubmitUnlessBusy(ctx, req.ProjectID, syncJobTypes, func() (*local.IdleJob, error) {
		return &local.IdleJob{
			Type: jobs.TypeResetToServer,
			Run: func(ctx context.Context, log io.Writer) error {
				return s.runReset(ctx, log, req.ProjectID, url, agreed, req.ForgetPublications)
			},
		}, nil
	})
}

// errUnpushedChanged is the refusal of a reset whose unpushed versions are
// not the ones its caller agreed to delete.
var errUnpushedChanged error = concurrentError("the unpushed versions changed after the reset was asked for; nothing was deleted: look at them and reset again")

// runReset is the body of a reset job. agreed holds the IDs of the
// unpushed versions the caller agreed to delete.
func (s *Service) runReset(ctx context.Context, log io.Writer, projectID uuid.UUID, url string, agreed map[string]bool, forget bool) error {
	c, link, err := s.startSyncJob(ctx, projectID, url, "reset")
	if err != nil {
		return err
	}
	v, err := s.viewOf(ctx, link)
	if err != nil {
		return err
	}

	unpushed := v.unpushed() // oldest first
	ids := make([]string, len(unpushed))
	for i, pv := range unpushed {
		ids[len(unpushed)-1-i] = pv.ID
	}
	if len(ids) != len(agreed) || slices.ContainsFunc(ids, func(id string) bool { return !agreed[id] }) {
		return errUnpushedChanged
	}
	if len(ids) == 0 {
		fmt.Fprintln(log, "no unpushed version to delete")
	} else {
		jobs.ReportStage(ctx, "delete_versions")
		s.step(ctx, "delete_versions")
		err := s.local.DeleteVersions(ctx, local.DeleteVersionsRequest{
			ProjectID:          projectID,
			VersionIDs:         ids,
			ForgetPublications: forget,
			Then: func(tx *gorm.DB, deletedTags map[string]string) (map[string]string, error) {
				// The link is checked first: a removed link has no copy,
				// which would read as every version unpushed.
				if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
					return nil, err
				}
				if err := requireNoUnpushed(tx, link); err != nil {
					return nil, err
				}
				return serverTagsBack(tx, link, deletedTags)
			},
		})
		switch {
		case errors.Is(err, local.ErrVersionNotHead):
			// A version was recorded on top of them after the job read
			// them. Nothing deletes a version while the job runs.
			return fmt.Errorf("%w (%v)", errUnpushedChanged, err)
		case err != nil:
			return err
		}
		for _, id := range ids {
			fmt.Fprintf(log, "deleted unpushed version %s\n", local.ShortID(id))
		}
	}

	s.step(ctx, "pull_versions")
	if v, err = s.viewOf(ctx, link); err != nil {
		return err
	}
	if v.projectState() == StateDiverged {
		// A version was recorded here after the delete.
		return s.diverged(ctx, c, v)
	}
	pulled, err := s.pullOnto(ctx, c, log, link, v, "", func(TagSync) bool { return false })
	if err != nil {
		return err
	}
	return jobs.ReportResult(ctx, ResetResult{Deleted: append([]string{}, ids...), Pulled: pulled.Pulled})
}

// requireNoUnpushed runs in the transaction of a reset's delete, after the
// agreed versions are deleted: it fails with errUnpushedChanged when a
// version of the project is still not in the copy of the link's line, so
// the delete leaves no unpushed version the caller did not see, and
// deletes nothing when one appeared.
func requireNoUnpushed(tx *gorm.DB, link *ProjectLink) error {
	var n int64
	err := tx.Model(&local.ProjectVersion{}).
		Where("project_id = ? AND id NOT IN (?)", link.ProjectID, tx.Model(&ServerVersion{}).Select("id").Where("link_id = ?", link.ID)).
		Count(&n).Error
	if err != nil {
		return fmt.Errorf("checking the unpushed versions: %w", err)
	}
	if n > 0 {
		return errUnpushedChanged
	}
	return nil
}

// serverTagsBack is the Then of a reset's delete: it runs in the delete's
// transaction with the tags the deleted versions had (deletedTags), and
// returns the ones to put back. It first checks that the link still
// exists (requireLink), so a reset whose link was removed meanwhile
// deletes nothing. A tag whose row in the copy has a version
// both sides last agreed on (SyncedVersionID) goes back on that version,
// which is on this machine: the tag then reads in sync, or changed on the
// server, and is never sent as removed. Doing it in the delete's
// transaction keeps it when the job stops after the delete, whatever
// stops it. A tag only this machine had (no row, or a row with no agreed
// version: the server's tag then reads changed on the server) goes with
// its version, and nothing lists it.
//
// The agreed version is always on this machine: it never names a version
// that is not on the server, and this machine deletes none of those while
// the link exists. Should it not be, the tag's agreement is forgotten
// (forgetTagAgreed) rather than leaving a tag that reads removed here, so
// the tag reads changed on the server, and a pull brings the server's
// down.
func serverTagsBack(tx *gorm.DB, link *ProjectLink, deletedTags map[string]string) (map[string]string, error) {
	if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
		return nil, err
	}
	if len(deletedTags) == 0 {
		return nil, nil
	}
	var rows []ServerTag
	if err := tx.Where("link_id = ? AND name IN ?", link.ID, slices.Sorted(maps.Keys(deletedTags))).Order("name").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading the server's tags: %w", err)
	}
	back := make(map[string]string, len(rows))
	for _, r := range rows {
		if r.SyncedVersionID == nil {
			continue
		}
		var n int64
		if err := tx.Model(&local.ProjectVersion{}).Where("project_id = ? AND id = ?", link.ProjectID, *r.SyncedVersionID).Count(&n).Error; err != nil {
			return nil, fmt.Errorf("checking version %s: %w", local.ShortID(*r.SyncedVersionID), err)
		}
		if n > 0 {
			back[r.Name] = *r.SyncedVersionID
			continue
		}
		if err := forgetTagAgreed(tx, link.ID, r.Name); err != nil {
			return nil, err
		}
	}
	return back, nil
}
