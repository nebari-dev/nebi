package server

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"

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
// tags on the deleted versions go with them; a tag that the server has
// goes back where the server has it, since the change made here went with
// its version, and is recorded as agreed. Other tags that were changed
// here stay as they are, and the server's other tag changes come down as a
// pull brings them. Nothing is installed and no file is written: the
// project directory keeps its pixi.toml and pixi.lock, which the next
// install treats as unsaved changes when they are in no version.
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
// keeps it, and running it again pulls the rest. It also fails with the
// errors of Refresh (nothing changes) and of a pull, and with ErrNotLinked
// or local.ErrNotFound when the link or the project goes while it runs.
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
	deletedTags := map[string]bool{}
	if len(unpushed) == 0 {
		fmt.Fprintln(log, "no unpushed version to delete")
	} else {
		ids := make([]string, len(unpushed))
		for i, pv := range unpushed {
			ids[len(unpushed)-1-i] = pv.ID
			for _, name := range pv.Tags {
				if name != local.LatestTag {
					deletedTags[name] = true
				}
			}
		}
		jobs.ReportStage(ctx, "delete_versions")
		s.step(ctx, "delete_versions")
		err := s.local.DeleteVersions(ctx, local.DeleteVersionsRequest{ProjectID: projectID, VersionIDs: ids, ForgetPublications: forget})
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

	if v, err = s.viewOf(ctx, link); err != nil {
		return err
	}
	if v.projectState() == StateDiverged {
		// A version was recorded here after the delete.
		return s.diverged(ctx, c, v)
	}
	return s.pullOnto(ctx, c, log, link, v, "", func(name string) bool { return deletedTags[name] })
}
