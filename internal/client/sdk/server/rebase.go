package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// errRebaseLineChanged: the copy of the server's line no longer holds a
// version the rebase read from it, or the link went, while the rebase ran.
var errRebaseLineChanged error = concurrentError("the copy of the server's line changed during the rebase; rebase again")

// Rebase submits a rebase job of the project and returns it
// (https://github.com/nebari-dev/nebi/issues/733, "Rebase"). It is what the
// user runs after a refused push (ErrNotLatest) or a diverged pull
// (ErrDiverged).
//
// The job refreshes the copy of the server's line, which fetches the files
// of every server version that is not on this machine. Then, in one
// transaction (local.RebaseVersions), it records those server versions
// from the copy, with their IDs checked against their files, and records
// every unpushed version again on top of the server's latest, in the order
// of their bases, with the same files, author, description and origin and
// a new creation time, so a new ID. Tags, the installed marker and the
// other project pointers move to the new IDs, the old rows are deleted,
// and the publication records follow through the version hooks. Either all
// of that happens or nothing does. The job's result (jobs.Job.Result) is a
// RebaseResult, each old ID with its new ID, oldest first. A rebase writes
// no file and does not push: the project directory and an installed
// environment stay as they are, and the user pushes afterwards.
//
// A project whose unpushed versions all build on the server's latest has
// nothing to rebase, and the job fails with ErrNothingToRebase, unless one
// of them is dated after this machine's clock. The server refuses a
// version dated more than five minutes after its own clock
// (invalid_creation_time, assumption 20), and the fix is to correct the
// clock and rebase, which dates the unpushed versions again on the version
// they are on. Any version dated after this machine's clock counts, not
// only one more than five minutes after it: the skew can be split between
// this machine and the server, so a version a few minutes ahead here can
// be more than five minutes ahead there.
//
// The job fails with the errors of Refresh (nothing changes), with
// ErrNothingToRebase, with ErrVersionRejected for a server version whose
// files do not match its ID, with an error that wraps local.ErrVersionOnServer
// when an unpushed version is in the copy of another link's line (removing
// that link lifts it; see VersionChanged), with ErrNotLinked or
// local.ErrNotFound when the link or the project goes while it runs, and
// with an error that says to rebase again when versions were recorded here
// or the copy changed meanwhile. A rebase that fails leaves the project as
// it was.
//
// Rebase itself makes no network call. It returns ErrNotConnected and
// ErrAuthExpired from the connection, local.ErrNotFound for an unknown
// project, ErrNotLinked for a project with no link on the connected server,
// and a *local.BusyError (local.ErrProjectBusy) while a push, pull, rebase
// or reset of the project is pending or running. The job waits its turn
// behind the project's other jobs, such as an install.
func (s *Service) Rebase(ctx context.Context, projectID uuid.UUID) (*jobs.Job, error) {
	url, err := s.prepareSyncJob(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.local.SubmitUnlessBusy(ctx, projectID, syncJobTypes, func() (*local.IdleJob, error) {
		return &local.IdleJob{
			Type: jobs.TypeRebase,
			Run: func(ctx context.Context, log io.Writer) error {
				return s.runRebase(ctx, log, projectID, url)
			},
		}, nil
	})
}

// prepareSyncJob checks, with no network call, that a rebase or a reset of
// the project can be asked for: there is a connection and the project has
// a link on it. It returns the connection's URL, the only server the job
// then works with.
func (s *Service) prepareSyncJob(ctx context.Context, projectID uuid.UUID) (string, error) {
	if s.local == nil {
		return "", errNoLocal
	}
	c, err := s.connected(ctx)
	if err != nil {
		return "", err
	}
	if _, err := s.activeLink(ctx, c, projectID); err != nil {
		return "", err
	}
	return c.conn.URL, nil
}

// startSyncJob is the start of a pull, rebase or reset job (what names
// it): the connection must still be the one the job was asked on, url;
// the project's link to it is read, and refreshed. It returns the link as
// the refresh committed it.
func (s *Service) startSyncJob(ctx context.Context, projectID uuid.UUID, url, what string) (*apiClient, *ProjectLink, error) {
	c, err := s.connected(ctx)
	if err != nil {
		return nil, nil, err
	}
	if c.conn.URL != url {
		return nil, nil, fmt.Errorf("%w: the connection changed after the %s was asked for", ErrNotConnected, what)
	}
	link, err := s.activeLink(ctx, c, projectID)
	if err != nil {
		return nil, nil, err
	}
	jobs.ReportStage(ctx, "refresh")
	if err := s.refreshLink(ctx, c, link); err != nil {
		return nil, nil, err
	}
	return c, link, nil
}

// viewOf reads the project's view after a refresh of link, and returns
// linkRemoved's error when the project no longer has that link.
func (s *Service) viewOf(ctx context.Context, link *ProjectLink) (*syncView, error) {
	v, err := s.loadView(ctx, link.ProjectID)
	if err != nil {
		return nil, err
	}
	if v.link == nil || v.link.ID != link.ID {
		return nil, linkRemoved(s.db.WithContext(ctx), link.ProjectID)
	}
	return v, nil
}

// rebasePlan is what a rebase does, computed from the view.
type rebasePlan struct {
	// unpushed is the chain to move, oldest first.
	unpushed []local.ProjectVersionSummary
	// server are the versions of the server's line that are not on this
	// machine, the first first: they are recorded under the chain.
	server []ServerVersion
	// onto is the version the chain ends up on: the last of server, or
	// the base of unpushed[0] when server is empty ("" for none).
	onto string
}

// planRebase returns what a rebase of the view does, with now the clock
// the rebase dates the moved versions with, or ErrNothingToRebase. A
// rebase is needed when an unpushed version needs one (SyncNeedsRebase),
// or when one is dated after now: the server may refuse that one (see
// Rebase), and dating the chain again on the version it is on fixes it
// once the clock is right.
func planRebase(v *syncView, now time.Time) (*rebasePlan, error) {
	p := &rebasePlan{unpushed: v.unpushed()}
	needs, ahead := false, false
	for _, pv := range p.unpushed {
		needs = needs || v.state[pv.ID] == SyncNeedsRebase
		ahead = ahead || pv.CreatedAt.After(now)
	}
	if !needs && !ahead {
		switch {
		case len(p.unpushed) == 0 && len(v.serverOnly()) > 0:
			return nil, fmt.Errorf("%w: no version here is unpushed; pull to get the server's versions", ErrNothingToRebase)
		case len(p.unpushed) == 0:
			return nil, fmt.Errorf("%w: no version here is unpushed", ErrNothingToRebase)
		}
		return nil, fmt.Errorf("%w: %s on the server's latest version, and none is dated after this machine's clock; push (if the server refused a creation time, correct this machine's clock first)",
			ErrNothingToRebase, unpushedBuild(len(p.unpushed)))
	}
	if needs {
		p.server = v.serverOnly()
	}
	switch {
	case len(p.server) > 0:
		p.onto = p.server[len(p.server)-1].ID
	case p.unpushed[0].BaseVersionID != nil:
		p.onto = *p.unpushed[0].BaseVersionID
	}
	return p, nil
}

// unpushedBuild says that the n unpushed versions build on something.
func unpushedBuild(n int) string {
	if n == 1 {
		return "the unpushed version builds"
	}
	return fmt.Sprintf("the %d unpushed versions build", n)
}

// runRebase is the body of a rebase job.
func (s *Service) runRebase(ctx context.Context, log io.Writer, projectID uuid.UUID, url string) error {
	_, link, err := s.startSyncJob(ctx, projectID, url, "rebase")
	if err != nil {
		return err
	}
	v, err := s.viewOf(ctx, link)
	if err != nil {
		return err
	}
	// sdk/local dates the moved versions with the system clock, so the
	// creation times are compared with that clock, not Options.Now.
	plan, err := planRebase(v, time.Now())
	if err != nil {
		return err
	}
	req, err := s.rebaseRequest(ctx, link, plan)
	if err != nil {
		return err
	}

	jobs.ReportStage(ctx, "rebase")
	s.step(ctx, "rebase")
	moved, err := s.local.RebaseVersions(ctx, req)
	switch {
	case errors.Is(err, local.ErrVersionIDMismatch):
		return rejectedHere(err)
	case errors.Is(err, local.ErrRebaseMismatch):
		return fmt.Errorf("a version was recorded here during the rebase; rebase again: %w", err)
	case err != nil:
		return err
	}
	for _, sv := range plan.server {
		fmt.Fprintf(log, "recorded version %s, pushed by %s\n", local.ShortID(sv.ID), sv.PushedBy)
	}
	for _, m := range moved {
		fmt.Fprintf(log, "rebased version %s as %s\n", local.ShortID(m.OldID), local.ShortID(m.NewID))
	}
	onto := "no version"
	if plan.onto != "" {
		onto = "version " + local.ShortID(plan.onto)
	}
	fmt.Fprintf(log, "moved %d %s onto %s; push to send them\n", len(moved), pluralVersions(len(moved)), onto)
	return jobs.ReportResult(ctx, RebaseResult{Rebased: append([]local.RebasedVersion{}, moved...)})
}

// RebaseResult is the result (jobs.Job.Result) of a rebase job that
// completed.
type RebaseResult struct {
	// Rebased are the versions it recorded again, each old ID with its
	// new one, oldest first. Never nil.
	Rebased []local.RebasedVersion `json:"rebased"`
}

// pluralVersions is "version" or "versions".
func pluralVersions(n int) string {
	if n == 1 {
		return "version"
	}
	return "versions"
}

// rebaseRequest is the local.RebaseRequest of the plan, with the files of
// the server's versions read from the copy, where the refresh stored them.
// Its Then checks, in the rebase's transaction, that the link still exists
// and that the copy still holds each server version it records.
func (s *Service) rebaseRequest(ctx context.Context, link *ProjectLink, plan *rebasePlan) (local.RebaseRequest, error) {
	req := local.RebaseRequest{ProjectID: link.ProjectID, Onto: plan.onto}
	for _, pv := range plan.unpushed {
		req.Unpushed = append(req.Unpushed, pv.ID)
	}
	ids := make([]string, len(plan.server))
	for i, sv := range plan.server {
		ids[i] = sv.ID
	}
	if len(ids) > 0 {
		var rows []ServerVersion
		if err := s.db.WithContext(ctx).Where("link_id = ? AND id IN ?", link.ID, ids).Find(&rows).Error; err != nil {
			return req, fmt.Errorf("reading the server's versions from the copy of its line: %w", err)
		}
		byID := make(map[string]ServerVersion, len(rows))
		for _, r := range rows {
			byID[r.ID] = r
		}
		for _, id := range ids {
			row, ok := byID[id]
			if !ok || row.Manifest == "" || row.Lock == "" {
				return req, fmt.Errorf("%w: it holds no files of version %s", errRebaseLineChanged, local.ShortID(id))
			}
			req.ServerVersions = append(req.ServerVersions, pulledVersionOf(row))
		}
	}
	req.Then = func(tx *gorm.DB, _ []local.RebasedVersion) error {
		if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		var n int64
		if err := tx.Model(&ServerVersion{}).Where("link_id = ? AND id IN ?", link.ID, ids).Count(&n).Error; err != nil {
			return fmt.Errorf("reading the copy of the server's line: %w", err)
		}
		if int(n) != len(ids) {
			return fmt.Errorf("%w: it no longer holds every version the rebase records", errRebaseLineChanged)
		}
		return nil
	}
	return req, nil
}

// step runs the test seam s.beforeStep, when it is set.
func (s *Service) step(ctx context.Context, stage string) {
	if s.beforeStep != nil {
		s.beforeStep(ctx, stage)
	}
}
