package registry

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// Unpublish deletes a published object from its registry and returns the
// unpublish job. The object is deleted by the ID recorded on the
// publication (for OCI, DELETE /v2/<repository>/manifests/<digest>), so
// every tag on it goes too, and a pull by its digest stops working. A tag is
// never deleted by name.
//
// It returns ErrNotFound for an unknown publication, a *local.BusyError
// (errors.Is local.ErrProjectBusy) while a job for the project is pending or
// running, ErrNotPublished when the publication's status is not published,
// ErrRegistryRemoved when it has no saved registry, and
// ErrUnpublishUnsupported, without asking the registry, when the registry
// is known not to delete. It then marks the publication unpublishing and
// submits the job; see unpublishJob.
func (s *Service) Unpublish(ctx context.Context, publicationID uuid.UUID) (*jobs.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db.WithContext(ctx)
	pub, err := getPublication(db, publicationID)
	if err != nil {
		return nil, err
	}
	if err := s.settle(ctx, &pub.ProjectID); err != nil {
		return nil, err
	}
	// As in Publish, the checks, the write and the submit run under the
	// project SDK's lock and s.mu.
	job, err := s.local.SubmitWhenIdle(ctx, pub.ProjectID, func() (*local.IdleJob, error) {
		pub, err := getPublication(db, publicationID)
		if err != nil {
			return nil, err
		}
		if pub.Status != PublicationPublished {
			return nil, fmt.Errorf("%w: publication %s is %s", ErrNotPublished, pub.ID, pub.Status)
		}
		if pub.RegistryID == nil {
			return nil, fmt.Errorf("%w: publication %s: its registry was removed, or it was imported without a saved registry", ErrRegistryRemoved, pub.ID)
		}
		rec, err := getRegistry(db, *pub.RegistryID)
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: publication %s: its registry was removed", ErrRegistryRemoved, pub.ID)
		}
		if err != nil {
			return nil, err
		}
		if rec.Unpublish == Unsupported {
			return nil, fmt.Errorf("%w: %s", ErrUnpublishUnsupported, rec.Name)
		}
		if err := s.markUnpublishing(ctx, pub.ID); err != nil {
			return nil, err
		}
		return &local.IdleJob{
			Type:      jobs.TypeUnpublish,
			Run:       s.unpublishJob(pub.ID),
			VersionID: pub.VersionID,
			// Put the row back as it was, error and job included.
			Undo: func(ctx context.Context) error {
				if err := db.WithContext(ctx).Save(pub).Error; err != nil {
					return fmt.Errorf("putting back publication %s: %w", pub.ID, err)
				}
				return nil
			},
		}, nil
	})
	if err != nil {
		return nil, err
	}
	s.setJobID(ctx, []uuid.UUID{publicationID}, job.ID)
	return job, nil
}

// markUnpublishing marks a publication unpublishing, and clears the error
// of its last operation and its job ID.
func (s *Service) markUnpublishing(ctx context.Context, id uuid.UUID) error {
	err := s.db.WithContext(ctx).Model(&Publication{}).Where("id = ?", id).Updates(map[string]any{
		"status":     PublicationUnpublishing,
		"error_code": "",
		"error":      "",
		"job_id":     nil,
		"updated_at": s.db.NowFunc(),
	}).Error
	if err != nil {
		return fmt.Errorf("updating publication %s: %w", id, err)
	}
	return nil
}

// unpublishJob is the body of the unpublish job. When the object is gone
// from the registry, whether the job deleted it or it was gone already, the
// publication row is deleted and the job completes. Any failure, a cancel
// included, puts the row back to published with the error's code, and the
// job's error starts with that code.
func (s *Service) unpublishJob(pubID uuid.UUID) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		out := s.unpublishTarget(ctx, pubID, log)
		if out.err == nil {
			return s.deletePublication(ctx, pubID)
		}
		fmt.Fprintf(log, "unpublish failed: %s: %v\n", out.code, out.err)
		db := s.db.WithContext(context.WithoutCancel(ctx))
		row, err := findPublication(db, "id = ?", pubID)
		if err == nil && row != nil {
			err = recordFailure(db, *row, out.code, out.err.Error(), contextJobID(ctx))
		}
		if err != nil {
			return fmt.Errorf("putting back publication %s: %w", pubID, err)
		}
		if out.code == CodeCancelled {
			return ctx.Err()
		}
		return fmt.Errorf("%s: %w", out.code, out.err)
	}
}

// deletePublication deletes the row of an unpublished publication, also
// when the job is being cancelled: the object is gone by then.
func (s *Service) deletePublication(ctx context.Context, id uuid.UUID) error {
	if err := s.db.WithContext(context.WithoutCancel(ctx)).Delete(&Publication{}, "id = ?", id).Error; err != nil {
		return fmt.Errorf("deleting publication %s: %w", id, err)
	}
	return nil
}

// unpublishTarget deletes the publication's object and returns how it
// ended: a zero outcome when the object is gone.
//
// The object is looked up by its recorded ID first. When it is gone, the
// result the user wanted already holds. The tag is looked up too, only to
// say in the job log when it has moved to other content: such a tag keeps
// resolving, as only the recorded object is deleted. A successful delete
// marks the registry supported, and one the registry refuses as
// unsupported (ErrDeleteUnsupported) marks it unsupported, so later
// unpublishes there are refused without asking it.
func (s *Service) unpublishTarget(ctx context.Context, pubID uuid.UUID, log io.Writer) outcome {
	t, out, ok := s.openTarget(ctx, pubID)
	if !ok {
		return out
	}
	repo, id := t.pub.Repository, t.pub.Digest
	where := fmt.Sprintf("%s/%s@%s", t.rec.Host, repo, id)
	jobs.ReportStage(ctx, "unpublish "+t.rec.Host)
	fmt.Fprintf(log, "unpublishing %s (%s:%s)\n", where, repo, t.pub.Tag)

	switch _, err := t.reg.Stat(ctx, Ref{Repository: repo, ID: id}); {
	case ctx.Err() == nil && errors.Is(err, ErrReferenceNotFound):
		fmt.Fprintf(log, "%s is already gone from the registry\n", where)
		return outcome{}
	case err != nil:
		return failedWith(errorCode(ctx, err), err)
	}
	s.reportMovedTag(ctx, t, log)

	err := t.reg.Delete(ctx, repo, id)
	switch {
	case err == nil:
		fmt.Fprintf(log, "deleted %s and every tag on it\n", where)
		return s.setUnpublishSupport(ctx, t.rec.ID, Supported, outcome{})
	case ctx.Err() == nil && errors.Is(err, ErrReferenceNotFound):
		fmt.Fprintf(log, "%s is already gone from the registry\n", where)
		return outcome{}
	case ctx.Err() == nil && errors.Is(err, ErrDeleteUnsupported):
		return s.setUnpublishSupport(ctx, t.rec.ID, Unsupported, failedWith(CodeUnpublishUnsupported, fmt.Errorf("%w: %w", ErrUnpublishUnsupported, err)))
	default:
		return failedWith(errorCode(ctx, err), err)
	}
}

// reportMovedTag says in the job log when the publication's tag no longer
// names the published object. It changes nothing: the tag is not deleted.
func (s *Service) reportMovedTag(ctx context.Context, t *target, log io.Writer) {
	obj, err := t.reg.Stat(ctx, Ref{Repository: t.pub.Repository, Tag: t.pub.Tag})
	tag := fmt.Sprintf("%s/%s:%s", t.rec.Host, t.pub.Repository, t.pub.Tag)
	switch {
	case err == nil && obj.ID != t.pub.Digest:
		fmt.Fprintf(log, "the tag %s has moved to %s since it was published; only the published %s is deleted, so the tag keeps resolving to the other content\n", tag, obj.ID, t.pub.Digest)
	case ctx.Err() == nil && (errors.Is(err, ErrNotNebiBundle) || errors.Is(err, ErrBundleCorrupt)):
		fmt.Fprintf(log, "the tag %s has moved to other content since it was published; only the published %s is deleted, so the tag keeps resolving to the other content\n", tag, t.pub.Digest)
	}
}

// setUnpublishSupport records what an unpublish learned about the
// registry, and returns out, or a failure when the record cannot be
// written. The registry may have been removed since; then nothing is
// written.
func (s *Service) setUnpublishSupport(ctx context.Context, registryID uuid.UUID, support Support, out outcome) outcome {
	err := s.db.WithContext(context.WithoutCancel(ctx)).Model(&RegistryRecord{}).Where("id = ?", registryID).Update("unpublish", support).Error
	if err != nil && out.err == nil {
		return failedWith(CodeFailed, fmt.Errorf("recording that the registry deletes: %w", err))
	}
	return out
}

// ForgetPublication deletes a publication's record and does not contact
// the registry: what was published stays there. It is the way out when the
// registry was removed or cannot unpublish. It returns ErrNotFound for an
// unknown publication and a *local.BusyError (errors.Is
// local.ErrProjectBusy) while a job for the project is pending or running,
// which is also when a publication can be publishing or unpublishing.
func (s *Service) ForgetPublication(ctx context.Context, publicationID uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db := s.db.WithContext(ctx)
	pub, err := getPublication(db, publicationID)
	if err != nil {
		return err
	}
	// A row left publishing or unpublishing by a job that has ended is
	// repaired first. Any other such row has an active job, which WhenIdle
	// refuses.
	if err := s.settle(ctx, &pub.ProjectID); err != nil {
		return err
	}
	return s.local.WhenIdle(ctx, pub.ProjectID, func() error {
		res := db.Delete(&Publication{}, "id = ?", publicationID)
		if res.Error != nil {
			return fmt.Errorf("deleting publication %s: %w", publicationID, res.Error)
		}
		return nil
	})
}
