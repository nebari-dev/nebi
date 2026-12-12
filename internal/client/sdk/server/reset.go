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

// ResetToServer submits a job that resets the project to the server's
// line ("take theirs", https://github.com/nebari-dev/nebi/issues/733): it
// deletes every unpushed version and pulls the server's latest version. It
// is the only operation of this package that loses work; the UI and the
// CLI ask first. forgetPublications confirms deleting versions that are
// published: their publication records are deleted with them, the registry
// keeps what was published, and nebi can no longer unpublish it.
//
// The job refreshes the copy of the server's line, then deletes the
// unpushed versions, newest first, in one transaction, with
// local.DeleteVersions, and then records the server's versions that are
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
// an unpushed version has publication records and forgetPublications is
// false; with an error that wraps local.ErrVersionOnServer when an unpushed
// version is in the copy of another link's line; and with
// local.ErrOnlyVersion when the project shares no version with the server,
// since a project keeps one version. A job that stops after the delete
// keeps it, with the tags it put back, and running it again, or any pull,
// automatic or not, pulls the rest. It also fails with the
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
func (s *Service) ResetToServer(ctx context.Context, projectID uuid.UUID, forgetPublications bool) (*jobs.Job, error) {
	url, err := s.prepareSyncJob(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.local.SubmitUnlessBusy(ctx, projectID, syncJobTypes, func() (*local.IdleJob, error) {
		return &local.IdleJob{
			Type: jobs.TypeResetToServer,
			Run: func(ctx context.Context, log io.Writer) error {
				return s.runReset(ctx, log, projectID, url, forgetPublications)
			},
		}, nil
	})
}

// runReset is the body of a reset job.
func (s *Service) runReset(ctx context.Context, log io.Writer, projectID uuid.UUID, url string, forget bool) error {
	c, link, err := s.startSyncJob(ctx, projectID, url, "reset")
	if err != nil {
		return err
	}
	v, err := s.viewOf(ctx, link)
	if err != nil {
		return err
	}

	unpushed := v.unpushed() // oldest first
	if len(unpushed) == 0 {
		fmt.Fprintln(log, "no unpushed version to delete")
	} else {
		ids := make([]string, len(unpushed))
		for i, pv := range unpushed {
			ids[len(unpushed)-1-i] = pv.ID
		}
		jobs.ReportStage(ctx, "delete_versions")
		s.step(ctx, "delete_versions")
		err := s.local.DeleteVersions(ctx, local.DeleteVersionsRequest{
			ProjectID:          projectID,
			VersionIDs:         ids,
			ForgetPublications: forget,
			Then: func(tx *gorm.DB, deletedTags map[string]string) (map[string]string, error) {
				return serverTagsBack(tx, link, deletedTags)
			},
		})
		switch {
		case errors.Is(err, local.ErrVersionNotHead):
			return fmt.Errorf("a version was recorded here during the reset; reset again: %w", err)
		case err != nil:
			return err
		}
		for _, id := range ids {
			fmt.Fprintf(log, "deleted unpushed version %s\n", id)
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
	return s.pullOnto(ctx, c, log, link, v, "", func(string) bool { return false })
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
