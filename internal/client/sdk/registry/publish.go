package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The codes of Publication.ErrorCode: why the last publish or unpublish of
// a publication failed. An unpublish job that fails also starts its error
// with the code.
const (
	// CodeAuthFailed: the registry refused the credentials, or there were
	// none.
	CodeAuthFailed = "auth_failed"
	// CodeDenied: the credentials may not push to, or delete in, the
	// repository.
	CodeDenied = "denied"
	// CodeUnreachable: the registry could not be reached.
	CodeUnreachable = "unreachable"
	// CodeTagExists: publish: the tag is already in the registry with other
	// content, which is not overwritten.
	CodeTagExists = "tag_exists"
	// CodeRegistryRemoved: the registry was removed while the job ran.
	CodeRegistryRemoved = "registry_removed"
	// CodeCancelled: the job was cancelled before this target finished.
	CodeCancelled = "cancelled"
	// CodeInterrupted: the process stopped before this target finished.
	CodeInterrupted = "interrupted"
	// CodeUnpublishUnsupported: unpublish: the registry refused to delete a
	// manifest.
	CodeUnpublishUnsupported = "unpublish_unsupported"
	// CodeFailed: anything else. The publication's Error has the text.
	CodeFailed = "failed"
)

// PublishTarget is one registry a version is published to, and the
// reference it is published under there.
type PublishTarget struct {
	RegistryID uuid.UUID
	// Repository has no host, for example "nebari-dev/my-env".
	Repository string
	Tag        string
}

// PublishRequest publishes one version of a project.
type PublishRequest struct {
	ProjectID uuid.UUID
	// VersionID names the version: its ID, or a prefix of it as
	// local.Service.ResolveVersion takes. The publications record the full
	// ID.
	VersionID string
	// Targets has at least one entry and names no registry twice.
	Targets []PublishTarget
}

// TargetError is the error Publish returns when one target of the request
// is refused. Index is the target's place in PublishRequest.Targets, so a
// caller can point at it. It wraps why: ErrInvalidTarget,
// ErrInvalidReference, ErrNotFound (no such registry), ErrReferenceTaken or
// ErrAlreadyPublished.
type TargetError struct {
	Index int
	Err   error
}

func (e *TargetError) Error() string { return fmt.Sprintf("publish target %d: %v", e.Index, e.Err) }

// Unwrap makes errors.Is match the sentinel the error wraps.
func (e *TargetError) Unwrap() error { return e.Err }

// PublishDefaults is what a publish form starts from: the version a ref
// names and one target per registry for it.
type PublishDefaults struct {
	// VersionID is the full ID of the version, so a caller that named it by
	// a tag, latest or a prefix knows which version the targets are for.
	VersionID string
	Targets   []PublishTarget
}

// PublishDefaults resolves ref, as local.Service.ResolveVersion does, and
// returns the version's full ID with one target per registry, ordered as
// ListRegistries orders them. For a registry the version already has a
// publication in, the target is that publication's reference, so a retry or
// a repeat publishes under the same one. Otherwise the repository is
// <namespace>/<project name>, or the project name for a registry with no
// namespace, and the tag is the version's short ID.
//
// An unknown project or version is local.ErrNotFound, and a ref that
// ResolveVersion refuses is its error.
func (s *Service) PublishDefaults(ctx context.Context, projectID uuid.UUID, ref string) (*PublishDefaults, error) {
	v, err := s.local.ResolveVersion(ctx, projectID, ref)
	if err != nil {
		return nil, err
	}
	name, err := s.projectName(ctx, projectID)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var regs []RegistryRecord
	if err := db.Order("name").Order("id").Find(&regs).Error; err != nil {
		return nil, fmt.Errorf("listing registries: %w", err)
	}
	var pubs []Publication
	if err := db.Where("project_id = ? AND version_id = ? AND registry_id IS NOT NULL", projectID, v.ID).Find(&pubs).Error; err != nil {
		return nil, fmt.Errorf("reading the version's publications: %w", err)
	}
	existing := make(map[uuid.UUID]Publication, len(pubs))
	for _, p := range pubs {
		existing[*p.RegistryID] = p
	}
	out := make([]PublishTarget, 0, len(regs))
	for _, reg := range regs {
		t := PublishTarget{RegistryID: reg.ID, Repository: name, Tag: local.ShortID(v.ID)}
		if reg.Namespace != "" {
			t.Repository = reg.Namespace + "/" + name
		}
		if p, ok := existing[reg.ID]; ok {
			t.Repository, t.Tag = p.Repository, p.Tag
		}
		out = append(out, t)
	}
	return &PublishDefaults{VersionID: v.ID, Targets: out}, nil
}

// projectName returns the project's name, or local.ErrNotFound.
func (s *Service) projectName(ctx context.Context, projectID uuid.UUID) (string, error) {
	names, err := s.local.ProjectNames(ctx, []uuid.UUID{projectID})
	if err != nil {
		return "", err
	}
	name, ok := names[projectID]
	if !ok {
		return "", fmt.Errorf("%w: project %s", local.ErrNotFound, projectID)
	}
	return name, nil
}

// ListPublications returns every publication of the project's versions,
// oldest first. A row left publishing or unpublishing by a job that has
// ended without finishing it, such as one cancelled before it started, is
// repaired first, as RecoverPublications repairs it. An unknown project is
// local.ErrNotFound.
func (s *Service) ListPublications(ctx context.Context, projectID uuid.UUID) ([]Publication, error) {
	if _, err := s.projectName(ctx, projectID); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.settle(ctx, &projectID); err != nil {
		return nil, err
	}
	var out []Publication
	if err := s.db.WithContext(ctx).Where("project_id = ?", projectID).Order("created_at").Order("id").Find(&out).Error; err != nil {
		return nil, fmt.Errorf("listing publications: %w", err)
	}
	return out, nil
}

// Publish sends one version of a project to one or more registries, each
// under its own reference, and returns the publish job.
//
// Every check runs before anything is written, so a refused request leaves
// no row behind. It returns local.ErrNotFound for an unknown project or
// version, a *local.BusyError (errors.Is local.ErrProjectBusy) while a job
// for the project is pending or running, ErrInvalidTarget when there is no
// target, and for a refused target a *TargetError that wraps
// ErrInvalidTarget (a registry or a reference named twice),
// ErrInvalidReference, ErrNotFound (no such registry), ErrReferenceTaken or
// ErrAlreadyPublished.
//
// It then writes a publishing row for each target, in place of the row the
// version already has in that registry, and submits one publish job. The
// job handles the targets one after another, and a target that fails does
// not stop the others; see publishTarget. Each row ends published, with
// the object's ID in Digest, or failed, with ErrorCode and Error. A row
// that was published before the attempt is not failed by it: it ends
// published as it was, with the attempt's ErrorCode and Error (see
// afterFailure). The job fails, naming the failed registries, when any
// target failed.
func (s *Service) Publish(ctx context.Context, req PublishRequest) (*jobs.Job, error) {
	if err := checkTargets(req.Targets); err != nil {
		return nil, err
	}
	v, err := s.local.ResolveVersion(ctx, req.ProjectID, req.VersionID)
	if err != nil {
		return nil, err
	}
	bundle := Bundle{Manifest: []byte(v.Manifest), Lock: []byte(v.Lock)}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.settle(ctx, &req.ProjectID); err != nil {
		return nil, err
	}
	// The checks of the rows, their writes and the submit run under the
	// project SDK's lock, so no other job can be submitted for the project
	// in between, and under s.mu, so no other publish, unpublish or
	// registry removal can change the rows the checks read.
	var plan *publishPlan
	job, err := s.local.SubmitWhenIdle(ctx, req.ProjectID, func() (*local.IdleJob, error) {
		var err error
		if plan, err = s.planPublish(ctx, req.ProjectID, v.ID, req.Targets); err != nil {
			return nil, err
		}
		if err := s.writePlan(ctx, plan); err != nil {
			return nil, err
		}
		return &local.IdleJob{
			Type:      jobs.TypePublish,
			Run:       s.publishJob(plan, bundle),
			VersionID: v.ID,
			Undo:      func(ctx context.Context) error { return s.undoPlan(ctx, plan) },
		}, nil
	})
	if err != nil {
		return nil, err
	}
	s.setJobID(ctx, plan.rowIDs(), job.ID)
	return job, nil
}

// checkTargets runs the checks that need nothing but the request.
func checkTargets(targets []PublishTarget) error {
	if len(targets) == 0 {
		return fmt.Errorf("%w: no targets", ErrInvalidTarget)
	}
	seen := make(map[uuid.UUID]bool, len(targets))
	for i, t := range targets {
		if seen[t.RegistryID] {
			return &TargetError{Index: i, Err: fmt.Errorf("%w: registry %s is named twice", ErrInvalidTarget, t.RegistryID)}
		}
		seen[t.RegistryID] = true
		if err := checkRepository(t.Repository); err != nil {
			return &TargetError{Index: i, Err: err}
		}
		if err := checkTag(t.Tag); err != nil {
			return &TargetError{Index: i, Err: err}
		}
	}
	return nil
}

// publishPlan is what Publish writes: one row per target, in the order of
// the request.
type publishPlan struct {
	targets []plannedTarget
}

type plannedTarget struct {
	// row is the target's row as Publish writes it.
	row Publication
	// prev is the row it replaces, nil when it is new. Publish puts it
	// back if the job cannot be submitted.
	prev *Publication
	// dropped is the version's failed row in the registry, deleted when
	// row takes over prev, a row of the version whose registry was
	// removed. Publish puts it back too.
	dropped *Publication
	// name is the registry's name, for the job log and error.
	name string
}

func (p *publishPlan) rowIDs() []uuid.UUID {
	ids := make([]uuid.UUID, len(p.targets))
	for i, t := range p.targets {
		ids[i] = t.row.ID
	}
	return ids
}

// planPublish checks each target against the registries and the
// publications, and returns the rows to write.
//
// The version's row in a registry is replaced unless it is published under
// another reference (ErrAlreadyPublished): a failed one is retried, and a
// published one under the same reference is published again, which repairs
// a tag deleted in the registry. A reference held by any other row is
// ErrReferenceTaken, except a row of the same version whose registry was
// removed: it becomes the target's row, as the same reference in a
// registry added again is the same place. A failed row of the version in
// the registry is then dropped, since the version has one row per
// registry.
func (s *Service) planPublish(ctx context.Context, projectID uuid.UUID, versionID string, targets []PublishTarget) (*publishPlan, error) {
	db := s.db.WithContext(ctx)
	plan := &publishPlan{}
	refs := make(map[string]bool, len(targets))
	for i, t := range targets {
		refuse := func(err error) (*publishPlan, error) { return nil, &TargetError{Index: i, Err: err} }
		rec, err := getRegistry(db, t.RegistryID)
		if err != nil {
			return refuse(err)
		}
		ref := rec.Host + "/" + t.Repository + ":" + t.Tag
		if refs[ref] {
			return refuse(fmt.Errorf("%w: two targets name %s", ErrInvalidTarget, ref))
		}
		refs[ref] = true

		own, err := findPublication(db, "project_id = ? AND version_id = ? AND registry_id = ?", projectID, versionID, rec.ID)
		if err != nil {
			return nil, err
		}
		if own != nil && own.Status == PublicationPublished && (own.Repository != t.Repository || own.Tag != t.Tag) {
			return refuse(fmt.Errorf("%w: %s as %s/%s:%s", ErrAlreadyPublished, rec.Name, own.Host, own.Repository, own.Tag))
		}
		holder, err := findPublication(db, "host = ? AND repository = ? AND tag = ?", rec.Host, t.Repository, t.Tag)
		if err != nil {
			return nil, err
		}
		var dropped *Publication
		if holder != nil && (own == nil || holder.ID != own.ID) {
			orphan := holder.RegistryID == nil && holder.ProjectID == projectID && holder.VersionID == versionID
			if !orphan || (own != nil && own.Status != PublicationFailed) {
				return refuse(fmt.Errorf("%w: %s", ErrReferenceTaken, ref))
			}
			own, dropped = holder, own
		}

		row := Publication{
			ID:         uuid.New(),
			ProjectID:  projectID,
			VersionID:  versionID,
			RegistryID: &rec.ID,
			Host:       rec.Host,
			Repository: t.Repository,
			Tag:        t.Tag,
			Status:     PublicationPublishing,
		}
		if own != nil {
			row.ID, row.CreatedAt = own.ID, own.CreatedAt
			if own.Status == PublicationPublished {
				// Kept while the row is publishing: see afterFailure.
				row.Digest = own.Digest
			}
		}
		plan.targets = append(plan.targets, plannedTarget{row: row, prev: own, dropped: dropped, name: rec.Name})
	}
	return plan, nil
}

// findPublication returns the publication the condition matches, or nil.
func findPublication(db *gorm.DB, query string, args ...any) (*Publication, error) {
	var p Publication
	err := db.Where(query, args...).Take(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading publications: %w", err)
	}
	return &p, nil
}

// getPublication returns the publication with the given ID, or ErrNotFound.
func getPublication(db *gorm.DB, id uuid.UUID) (*Publication, error) {
	p, err := findPublication(db, "id = ?", id)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, fmt.Errorf("%w: publication %s", ErrNotFound, id)
	}
	return p, nil
}

// writePlan writes the plan's rows in one transaction. A reference taken
// since planPublish read the rows, as an import job of another project
// records its source without the service's lock, is ErrReferenceTaken
// for that target.
func (s *Service) writePlan(ctx context.Context, plan *publishPlan) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, t := range plan.targets {
			if t.dropped != nil {
				if err := tx.Delete(&Publication{}, "id = ?", t.dropped.ID).Error; err != nil {
					return err
				}
			}
			row := t.row
			var err error
			if t.prev != nil {
				err = tx.Save(&row).Error
			} else {
				err = tx.Create(&row).Error
			}
			if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: client_publications.host") {
				return &TargetError{Index: i, Err: fmt.Errorf("%w: %s/%s:%s", ErrReferenceTaken, row.Host, row.Repository, row.Tag)}
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	var target *TargetError
	if errors.As(err, &target) {
		return err
	}
	if err != nil {
		return fmt.Errorf("writing publications: %w", err)
	}
	return nil
}

// undoPlan puts back the rows writePlan replaced and deletes those it
// added, for a publish whose job could not be submitted.
func (s *Service) undoPlan(ctx context.Context, plan *publishPlan) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, t := range plan.targets {
			var err error
			if t.prev != nil {
				prev := *t.prev
				err = tx.Save(&prev).Error
			} else {
				err = tx.Delete(&Publication{}, "id = ?", t.row.ID).Error
			}
			if err == nil && t.dropped != nil {
				dropped := *t.dropped
				err = tx.Create(&dropped).Error
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("undoing the publications of a publish that did not start: %w", err)
	}
	return nil
}

// setJobID records the job on the rows it has not written yet; a row the
// job has written already carries its ID. It is best effort: the job is
// running by now, so a failure is not Publish's or Unpublish's to report,
// and the job records its ID on each row it writes. settle does not take a
// row without a job ID for a dead job's while the project has an active
// one.
func (s *Service) setJobID(ctx context.Context, rowIDs []uuid.UUID, jobID uuid.UUID) {
	_ = s.db.WithContext(context.WithoutCancel(ctx)).Model(&Publication{}).
		Where("id IN ? AND job_id IS NULL", rowIDs).Update("job_id", jobID).Error
}

// outcome is how one target of a job ended.
type outcome struct {
	status PublicationStatus
	digest string
	code   string
	err    error
}

func published(digest string) outcome {
	return outcome{status: PublicationPublished, digest: digest}
}

func failedWith(code string, err error) outcome {
	return outcome{status: PublicationFailed, code: code, err: err}
}

// errorCode returns the code of an error from a Registry or the secret
// store. A cancelled job is CodeCancelled whatever the call returned.
func errorCode(ctx context.Context, err error) string {
	switch {
	case ctx.Err() != nil:
		return CodeCancelled
	case errors.Is(err, ErrAuthFailed):
		return CodeAuthFailed
	case errors.Is(err, ErrDenied):
		return CodeDenied
	case errors.Is(err, ErrUnreachable):
		return CodeUnreachable
	default:
		return CodeFailed
	}
}

// errCancelled is the error of a target the job did not finish because it
// was cancelled.
var errCancelled = errors.New("the job was cancelled before this target finished")

// publishJob is the body of the publish job. It handles the targets one
// after another and records each one's outcome on its row as soon as it is
// known. When the job is cancelled, the target in flight and those not
// started are recorded as CodeCancelled, and the targets that finished keep
// their outcome. A job with a failed target fails with an error that names
// every failed target and wraps the first one's error, so the job's code is
// that target's cause.
func (s *Service) publishJob(plan *publishPlan, bundle Bundle) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		var failed []string
		var first error
		for i, t := range plan.targets {
			out := failedWith(CodeCancelled, errCancelled)
			if ctx.Err() == nil {
				out = s.publishTarget(ctx, t.row.ID, bundle, log)
			}
			if err := s.recordOutcome(ctx, t.row.ID, out); err != nil {
				return err
			}
			if out.code == CodeCancelled {
				for _, rest := range plan.targets[i+1:] {
					if err := s.recordOutcome(ctx, rest.row.ID, out); err != nil {
						return err
					}
				}
				return ctx.Err()
			}
			if out.status == PublicationFailed {
				failed = append(failed, fmt.Sprintf("%s (%s)", t.name, out.code))
				if first == nil {
					first = out.err
				}
			}
		}
		if len(failed) > 0 {
			return fmt.Errorf("publish failed for %s: %w", strings.Join(failed, ", "), first)
		}
		return nil
	}
}

// afterFailure returns the status and digest of a publishing row whose
// publish did not succeed. A row that was published before keeps its
// digest while it is publishing, and goes back to published with it: the
// failed attempt says nothing about what is in the registry, and without
// the digest the publication could no longer be unpublished. Any other row
// is failed.
func afterFailure(row Publication) (PublicationStatus, string) {
	if row.Digest != "" {
		return PublicationPublished, row.Digest
	}
	return PublicationFailed, ""
}

// recordFailure writes on a publication that its publish or unpublish
// ended without succeeding, with code and text and, when jobID is not nil,
// the job. A row in unpublishing goes back to published with its digest;
// any other row, a publishing one, ends as afterFailure says. The row is
// written only while it is still in the status it was read in, so a row
// that changed meanwhile is left alone.
func recordFailure(db *gorm.DB, row Publication, code, text string, jobID *uuid.UUID) error {
	status, digest := PublicationPublished, row.Digest
	if row.Status != PublicationUnpublishing {
		status, digest = afterFailure(row)
	}
	updates := map[string]any{
		"status":     status,
		"digest":     digest,
		"error_code": code,
		"error":      text,
		"updated_at": db.NowFunc(),
	}
	if jobID != nil {
		updates["job_id"] = *jobID
	}
	return db.Model(&Publication{}).Where("id = ? AND status = ?", row.ID, row.Status).Updates(updates).Error
}

// contextJobID returns the ID of the job ctx belongs to, or nil.
func contextJobID(ctx context.Context) *uuid.UUID {
	if id, ok := jobs.IDFromContext(ctx); ok {
		return &id
	}
	return nil
}

// recordOutcome writes how a target ended on its row, with the job's ID.
// It is written even when the job is being cancelled. A failure is written
// by recordFailure, with the outcome's code and error.
func (s *Service) recordOutcome(ctx context.Context, rowID uuid.UUID, out outcome) error {
	db := s.db.WithContext(context.WithoutCancel(ctx))
	text := ""
	if out.err != nil {
		text = out.err.Error()
	}
	var err error
	if out.status == PublicationFailed {
		var row *Publication
		row, err = findPublication(db, "id = ?", rowID)
		if err == nil && row != nil {
			err = recordFailure(db, *row, out.code, text, contextJobID(ctx))
		}
	} else {
		updates := map[string]any{
			"status":     out.status,
			"digest":     out.digest,
			"error_code": out.code,
			"error":      text,
			"updated_at": s.db.NowFunc(),
		}
		if jobID := contextJobID(ctx); jobID != nil {
			updates["job_id"] = *jobID
		}
		err = db.Model(&Publication{}).Where("id = ?", rowID).Updates(updates).Error
	}
	if err != nil {
		return fmt.Errorf("recording the outcome of publication %s: %w", rowID, err)
	}
	return nil
}

// target is what a job needs to reach the registry of one publication.
type target struct {
	pub *Publication
	rec *RegistryRecord
	reg Registry
}

// openTarget reads the publication and its registry and builds the one
// Registry value every request for the target goes through, so they share
// one authentication. A publication whose registry was removed is
// CodeRegistryRemoved.
func (s *Service) openTarget(ctx context.Context, rowID uuid.UUID) (*target, outcome, bool) {
	pub, err := getPublication(s.db.WithContext(ctx), rowID)
	if err != nil {
		return nil, failedWith(errorCode(ctx, err), err), false
	}
	if pub.RegistryID == nil {
		return nil, failedWith(CodeRegistryRemoved, fmt.Errorf("%w: its registry was removed", ErrRegistryRemoved)), false
	}
	rec, reg, err := s.openRegistry(ctx, *pub.RegistryID)
	if errors.Is(err, ErrNotFound) {
		return nil, failedWith(CodeRegistryRemoved, fmt.Errorf("%w: its registry was removed", ErrRegistryRemoved)), false
	}
	if err != nil {
		return nil, failedWith(errorCode(ctx, err), err), false
	}
	return &target{pub: pub, rec: rec, reg: reg}, outcome{}, true
}

// publishTarget publishes the bundle to one target and returns how it
// ended. The tag is looked up first. When it holds the same two files, the
// object there is recorded and nothing is pushed; when it holds anything
// else, the target fails with CodeTagExists and the tag is left alone.
// Otherwise the bundle is stored under the tag, with Put's progress in the
// job log. Only the target's tag is written.
//
// "The same files" compares the hashes of pixi.toml and pixi.lock, not the
// object's ID: an OCI manifest carries its reference and a creation time,
// so two publishes of the same files have different IDs.
func (s *Service) publishTarget(ctx context.Context, rowID uuid.UUID, bundle Bundle, log io.Writer) outcome {
	t, out, ok := s.openTarget(ctx, rowID)
	if !ok {
		fmt.Fprintf(log, "publication %s: %v\n", rowID, out.err)
		return out
	}
	ref := Ref{Repository: t.pub.Repository, Tag: t.pub.Tag}
	where := fmt.Sprintf("%s/%s:%s", t.rec.Host, ref.Repository, ref.Tag)
	jobs.ReportStage(ctx, "publish "+t.rec.Host)
	fmt.Fprintf(log, "publishing to %s (%s)\n", where, t.rec.Name)

	out = s.pushBundle(ctx, t.reg, ref, bundle, log)
	if out.status == PublicationPublished {
		fmt.Fprintf(log, "published %s as %s\n", where, out.digest)
	} else {
		fmt.Fprintf(log, "publish to %s failed: %s: %v\n", where, out.code, out.err)
	}
	return out
}

func (s *Service) pushBundle(ctx context.Context, reg Registry, ref Ref, bundle Bundle, log io.Writer) outcome {
	obj, err := reg.Stat(ctx, ref)
	switch {
	case err == nil:
		if obj.ManifestSHA256 == sha256Hex(bundle.Manifest) && obj.LockSHA256 == sha256Hex(bundle.Lock) {
			fmt.Fprintf(log, "the tag already holds this version; nothing to push\n")
			return published(obj.ID)
		}
		return failedWith(CodeTagExists, fmt.Errorf("%w (%s)", ErrTagExists, obj.ID))
	case ctx.Err() == nil && (errors.Is(err, ErrNotNebiBundle) || errors.Is(err, ErrBundleCorrupt)):
		// Something is under the tag, and it is not this bundle.
		return failedWith(CodeTagExists, fmt.Errorf("%w: %w", ErrTagExists, err))
	case ctx.Err() != nil || !errors.Is(err, ErrReferenceNotFound):
		// A refused lookup (ErrDenied, ErrAuthFailed) stops the push too:
		// a tag that can't be read can't be checked, and credentials that
		// may push and may not read would overwrite it. ghcr.io, quay.io,
		// docker.io and Harbor answer 404 for a tag in a repository that
		// does not exist yet.
		return failedWith(errorCode(ctx, err), err)
	}
	obj, err = reg.Put(ctx, ref.Repository, ref.Tag, bundle, log)
	if err != nil {
		return failedWith(errorCode(ctx, err), err)
	}
	return published(obj.ID)
}

// anyActive reports whether any of the jobs is pending or running.
func anyActive(byID map[uuid.UUID]jobs.Job) bool {
	for _, j := range byID {
		if j.Active() {
			return true
		}
	}
	return false
}

// RecoverPublications repairs the rows left by jobs that no longer exist,
// as after a restart: a row in publishing becomes failed with
// CodeInterrupted, or published again when it was published before (see
// afterFailure), and a row in unpublishing goes back to published, each
// with that code. A row whose job was cancelled before it started is repaired
// the same way, with CodeCancelled. The composition roots call it once at
// startup, after the job runner exists and before the client API serves.
func (s *Service) RecoverPublications(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settle(ctx, nil)
}

// settle repairs the rows in publishing or unpublishing whose job is no
// longer pending or running, of one project or, with nil, of every project.
// A job that has ended has written every row it was going to: the runner
// marks a job finished only after its body returns. So such a row was left
// by a job that never ran (cancelled while pending), panicked, or ran in a
// process that stopped. The caller holds s.mu, which Publish and Unpublish
// hold from writing a row until its job ID is recorded on it; a row whose
// job ID could not be recorded is left alone while the project has an
// active job.
func (s *Service) settle(ctx context.Context, projectID *uuid.UUID) error {
	db := s.db.WithContext(ctx)
	q := db.Where("status IN ?", []PublicationStatus{PublicationPublishing, PublicationUnpublishing})
	if projectID != nil {
		q = q.Where("project_id = ?", *projectID)
	}
	var rows []Publication
	if err := q.Find(&rows).Error; err != nil {
		return fmt.Errorf("reading unfinished publications: %w", err)
	}
	projectJobs := map[uuid.UUID]map[uuid.UUID]jobs.Job{}
	for _, row := range rows {
		byID, ok := projectJobs[row.ProjectID]
		if !ok {
			list, err := s.local.ProjectJobs(ctx, row.ProjectID)
			if err != nil {
				return fmt.Errorf("reading jobs of project %s: %w", row.ProjectID, err)
			}
			byID = make(map[uuid.UUID]jobs.Job, len(list))
			for _, j := range list {
				byID[j.ID] = j
			}
			projectJobs[row.ProjectID] = byID
		}
		var job *jobs.Job
		if row.JobID != nil {
			if j, ok := byID[*row.JobID]; ok {
				job = &j
			}
		} else if anyActive(byID) {
			// Its job could not be recorded on it (see setJobID); it is the
			// project's active job, as a project has one at a time.
			continue
		}
		if job != nil && job.Active() {
			continue
		}
		code, why := CodeInterrupted, "the process stopped before this target finished"
		switch {
		case job != nil && job.Status == jobs.StatusCancelled:
			code, why = CodeCancelled, errCancelled.Error()
		case job != nil && job.Status == jobs.StatusFailed:
			why = "the job ended before this target finished: " + job.Error
		}
		if err := recordFailure(db, row, code, why, nil); err != nil {
			return fmt.Errorf("repairing publication %s: %w", row.ID, err)
		}
	}
	return nil
}
