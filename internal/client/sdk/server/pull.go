package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
)

// PullRequest asks for a pull of a project's versions from the connected
// server.
type PullRequest struct {
	ProjectID uuid.UUID
	// VersionID is the version to pull, with every version before it in
	// the server's line that is not on this machine: a version ID, a unique
	// prefix of one, or a tag, on the server or here, named as the server
	// and this machine have them after the pull's refresh. Empty, or
	// "latest", means the server's latest version.
	VersionID string
	// ResetTags puts tags that were changed here back where the server
	// has them. Only a pull the user starts carries it.
	ResetTags bool
	// ResetTagsSeen, when ResetTags is false, puts back where the server
	// has them only these tags, each while it is still where the caller
	// saw it, here and on the server: the ones the user agreed to reset.
	// A tag changed here that is not among them, or no longer as it was
	// seen, is left as it is, and the job's log says so.
	ResetTagsSeen []TagSeen
}

// PullResult is the result (jobs.Job.Result) of a pull job that completed:
// what it brought to this machine.
type PullResult struct {
	// Pulled are the full IDs of the versions it recorded here, oldest
	// first. Never nil; empty when this machine had them all.
	Pulled []string `json:"pulled"`
	// Tags are the tag changes it made here, in the order made, one per
	// tag name. Never nil.
	Tags []PulledTag `json:"tags"`
}

// PulledTag is a tag change a pull made here.
type PulledTag struct {
	Name string `json:"name"`
	// VersionID is the full ID of the version the tag is on now; empty
	// when the pull removed it.
	VersionID string `json:"version_id"`
}

// pullJob is what Pull hands its job.
type pullJob struct {
	projectID uuid.UUID
	// ref names the version asked for (PullRequest.VersionID), "" for the
	// server's latest. The job resolves it after its refresh.
	ref string
	// reset says of a tag changed here whether to put it where the
	// server has it.
	reset func(TagSync) bool
	// url is the connection's URL when the pull was asked for. The job
	// pulls from nowhere else.
	url string
}

// pullTagRounds is how many times the tag step of a pull computes its
// changes again when a tag changed, here or in the copy, between the read
// and the write. A refresh or a tag change here can run at the same time.
const pullTagRounds = 3

// minPrefixLength is the shortest version ID prefix a pull resolves, as
// sdk/local's rule for naming a version.
const minPrefixLength = 4

var hexPattern = regexp.MustCompile(`^[0-9a-f]+$`)

// errLineChanged: the copy of the server's line no longer holds a version
// the pull read from it. A refresh replaced the line while the pull ran.
var errLineChanged error = concurrentError("the copy of the server's line changed during the pull; pull again")

// Pull submits a pull job of the project and returns it
// (https://github.com/nebari-dev/nebi/issues/733, "Pull").
//
// The job refreshes the copy of the server's line, which fetches the files
// of every server version that is not on this machine. A project that is
// diverged (an unpushed version is not based on the server's latest) fails
// with a *DivergedError (ErrDiverged) and nothing is recorded. Otherwise
// the job records the version asked for (or the server's latest) and every
// version before it in the line that is not on this machine, oldest first,
// each in a transaction of its own through local.RecordPulledVersion, from
// the files in the copy, with its ID checked against its files again; the
// copy's files of the version are emptied in the same transaction. This
// step makes no server call. Versions after the one asked for stay on the
// server only. A version that is already here records nothing, and is not
// an error.
//
// Then it brings the server's tag changes down: a tag that changed on the
// server only is set, moved or removed here, when the version the server
// has it on is on this machine. A tag changed here, or on both sides, is
// left as it is, unless ResetTags is set, or ResetTagsSeen names it as it
// still is: it is then put where the server has it, or removed here when the server has no such tag and it is not on
// an unpushed version. Each tag change is recorded as agreed in the
// transaction that makes it.
//
// A pull installs nothing, changes no installed version and writes no file:
// the project directory, its pixi.toml and pixi.lock, edited or not, and
// the installed environment stay as they are.
//
// A pull that is cancelled or fails keeps the versions it recorded: each
// has its base, so the history is valid, and the next pull records the
// rest. The job fails with the errors of Refresh (a failed refresh records
// nothing), with a *DivergedError, with ErrVersionRejected for a version
// whose files do not match its ID, with local.ErrNotFound for a named
// version that is neither here nor in the server's line after the refresh
// (local.ErrAmbiguousVersion and local.ErrInvalidRequest for a prefix of
// several, or one too short), and with ErrNotLinked when the link is
// removed while it runs.
//
// Pull itself makes no network call. It returns ErrNotConnected and
// ErrAuthExpired from the connection, local.ErrNotFound for an unknown
// project, ErrNotLinked for a project with no link on the connected server,
// local.ErrAmbiguousVersion for a prefix of several of the versions this
// machine and its copy of the server's line hold already, and a
// *local.BusyError (local.ErrProjectBusy) while a push, pull, rebase or
// reset of the project is pending or running. A name that matches none of
// them is left for the job: its refresh may bring the version. The job
// waits its turn behind the project's other jobs, such as an install.
func (s *Service) Pull(ctx context.Context, req PullRequest) (*jobs.Job, error) {
	if s.local == nil {
		return nil, errNoLocal
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	job, err := s.preparePull(ctx, c, req)
	if err != nil {
		return nil, err
	}
	return s.local.SubmitUnlessBusy(ctx, req.ProjectID, syncJobTypes, func() (*local.IdleJob, error) {
		return &local.IdleJob{
			Type: jobs.TypePull,
			Run: func(ctx context.Context, log io.Writer) error {
				return s.runPull(ctx, log, job)
			},
		}, nil
	})
}

// preparePull checks a pull request against this machine, with no network
// call. Of the version it names it refuses only a prefix that is ambiguous
// already: a refresh adds versions, so it cannot make the prefix unique.
func (s *Service) preparePull(ctx context.Context, c *apiClient, req PullRequest) (*pullJob, error) {
	if _, err := s.activeLink(ctx, c, req.ProjectID); err != nil {
		return nil, err
	}
	job := &pullJob{projectID: req.ProjectID, reset: tagChoice(req.ResetTags, req.ResetTagsSeen), url: c.conn.URL}
	if req.VersionID == local.LatestTag {
		return job, nil
	}
	job.ref = req.VersionID
	if job.ref == "" {
		return job, nil
	}
	v, err := s.loadView(ctx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	if _, err := resolvePullRef(v, job.ref); errors.Is(err, local.ErrAmbiguousVersion) {
		return nil, err
	}
	return job, nil
}

// resolvePullRef returns the full ID of the version ref names, among the
// versions on this machine and those in the copy of the server's line
// (https://github.com/nebari-dev/nebi/issues/733, "Client API and CLI": a
// version on the server only is named like any other). In order: a version
// ID, a tag on the server, a tag here, and a unique prefix of a version ID.
// A server tag comes before a tag here of the same name, because a pull
// takes the server's versions.
func resolvePullRef(v *syncView, ref string) (string, error) {
	lower := strings.ToLower(ref)
	if _, ok := v.here[lower]; ok {
		return lower, nil
	}
	if _, ok := v.onServer[lower]; ok {
		return lower, nil
	}
	for _, t := range v.tags {
		if t.Name == ref && t.VersionID != nil {
			return *t.VersionID, nil
		}
	}
	for _, pv := range v.versions {
		if slices.Contains(pv.Tags, ref) {
			return pv.ID, nil
		}
	}
	if !hexPattern.MatchString(lower) {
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
	for id := range v.here {
		match(id)
	}
	for id := range v.onServer {
		match(id)
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: no tag or version %q here or on the server", local.ErrNotFound, ref)
	case 1:
		return matches[0], nil
	}
	return "", fmt.Errorf("%w: %q matches more than one version here or on the server; use more characters", local.ErrAmbiguousVersion, ref)
}

// runPull is the body of a pull job.
func (s *Service) runPull(ctx context.Context, log io.Writer, job *pullJob) error {
	// Step 1: refresh. A refresh that fails records nothing.
	c, link, err := s.startSyncJob(ctx, job.projectID, job.url, "pull")
	if err != nil {
		return err
	}
	v, err := s.viewOf(ctx, link)
	if err != nil {
		return err
	}

	// Step 2: nothing is pulled onto a diverged project.
	if v.projectState() == StateDiverged {
		return s.diverged(ctx, c, v)
	}

	// Step 3: what to pull.
	target := ""
	if job.ref != "" {
		if target, err = resolvePullRef(v, job.ref); err != nil {
			return err
		}
	}
	res, err := s.pullOnto(ctx, c, log, link, v, target, job.reset)
	if err != nil {
		return err
	}
	return jobs.ReportResult(ctx, res)
}

// pullOnto is steps 4 and 5 of a pull of target ("" for the server's
// latest) onto the view v of a project that is not diverged: it records
// the versions from the copy, oldest first, and then brings the tags down,
// with reset saying of each tag name whether to put it back where the
// server has it when it was changed here (see pullTags). It returns what
// it brought.
func (s *Service) pullOnto(ctx context.Context, c *apiClient, log io.Writer, link *ProjectLink, v *syncView, target string, reset func(TagSync) bool) (PullResult, error) {
	res := PullResult{Pulled: []string{}, Tags: []PulledTag{}}
	chain, err := pullChain(v, target)
	if err != nil {
		return res, err
	}
	if len(chain) == 0 {
		fmt.Fprintln(log, "no version to pull: this machine has it")
	}
	for i, sv := range chain {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		jobs.ReportStage(ctx, "pull_versions")
		if err := s.recordPull(ctx, c, link, sv); err != nil {
			return res, err
		}
		res.Pulled = append(res.Pulled, sv.ID)
		fmt.Fprintf(log, "pulled version %s (%d of %d)\n", local.ShortID(sv.ID), i+1, len(chain))
		if s.pulled != nil {
			s.pulled(ctx, sv.ID)
		}
	}

	jobs.ReportStage(ctx, "pull_tags")
	tags, err := s.pullTags(ctx, log, link, reset)
	if err != nil {
		return res, err
	}
	res.Tags = tags
	return res, nil
}

// diverged is the error of a pull of a diverged project: the versions this
// machine is missing, with what changed in each.
func (s *Service) diverged(ctx context.Context, c *apiClient, v *syncView) error {
	missing, err := s.missing(ctx, v)
	if err != nil {
		return err
	}
	return &DivergedError{Host: c.host, LatestVersionID: deref(v.serverLatest()), Unpushed: len(v.unpushed()), Missing: missing}
}

// pullChain returns the versions a pull of target ("" for the server's
// latest) records: target and every version before it in the server's line
// that is not on this machine, the first first. It is empty when target is
// here, or when the server's line is empty. On a project that is not
// diverged, the versions here that are in the line are the start of it, so
// each version returned is based on the one before it, and the first on
// this machine's latest.
func pullChain(v *syncView, target string) ([]ServerVersion, error) {
	if target == "" {
		latest := v.serverLatest()
		if latest == nil {
			return nil, nil
		}
		target = *latest
	}
	if _, ok := v.here[target]; ok {
		return nil, nil
	}
	at, ok := v.onServer[target]
	if !ok {
		return nil, fmt.Errorf("%w: version %s is neither on this machine nor in the server's line", local.ErrNotFound, local.ShortID(target))
	}
	var out []ServerVersion
	for _, sv := range v.line[:at+1] {
		if _, here := v.here[sv.ID]; !here {
			out = append(out, sv)
		}
	}
	return out, nil
}

// recordPull records one server version on this machine from the files in
// the copy, after checking them against its ID, and empties them in the
// copy in the same transaction. The transaction checks that the link and
// the version are still in the copy: a refresh may run at the same time.
func (s *Service) recordPull(ctx context.Context, c *apiClient, link *ProjectLink, sv ServerVersion) error {
	var rows []ServerVersion
	if err := s.db.WithContext(ctx).Where("link_id = ? AND id = ?", link.ID, sv.ID).Limit(1).Find(&rows).Error; err != nil {
		return fmt.Errorf("reading version %s from the copy of the server's line: %w", local.ShortID(sv.ID), err)
	}
	if len(rows) == 0 {
		return fmt.Errorf("%w: version %s is not in it", errLineChanged, local.ShortID(sv.ID))
	}
	row := rows[0]
	if row.Manifest == "" || row.Lock == "" {
		return fmt.Errorf("%w: it holds no files of version %s", errLineChanged, local.ShortID(sv.ID))
	}
	if err := checkFiles(row, &serverapi.VersionWithFiles{ID: row.ID, Manifest: row.Manifest, Lock: row.Lock}); err != nil {
		return err
	}
	_, err := s.local.RecordPulledVersion(ctx, link.ProjectID, pulledVersionOf(row), func(tx *gorm.DB, v *local.ProjectVersion) error {
		if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&ServerVersion{}).Where("link_id = ? AND id = ?", link.ID, v.ID).Count(&n).Error; err != nil {
			return fmt.Errorf("reading the copy of the server's line: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("%w: version %s is not in it", errLineChanged, local.ShortID(v.ID))
		}
		return clearLocalFiles(tx, link.ProjectID)
	})
	switch {
	case errors.Is(err, local.ErrVersionIDMismatch):
		return rejectedHere(err)
	case errors.Is(err, local.ErrBaseNotLatest):
		// A version was recorded here after the refresh. When that
		// diverged the project, say so.
		if v, verr := s.loadView(ctx, link.ProjectID); verr == nil && v.link != nil && v.projectState() == StateDiverged {
			return s.diverged(ctx, c, v)
		}
		return fmt.Errorf("a version was recorded here during the pull: %w", err)
	}
	return err
}

// pulledVersionOf is a row of the copy, with its files, as sdk/local
// records it.
func pulledVersionOf(sv ServerVersion) local.PulledVersion {
	return local.PulledVersion{
		ID:                       sv.ID,
		BaseVersionID:            sv.BaseVersionID,
		EnvironmentSpecification: local.EnvironmentSpecification{Manifest: sv.Manifest, Lock: sv.Lock},
		ContentHash:              sv.ContentHash,
		Author:                   sv.Author,
		Description:              sv.Description,
		CreatedAt:                sv.CreatedAt,
	}
}

// tagChange is one tag a pull sets, moves or removes here.
type tagChange struct {
	name string
	// from is where the tag is here, to where it goes; "" for no version.
	from, to string
	// row is the copy's row of the tag the change was computed from, the
	// zero row when the copy has none.
	row ServerTag
}

// pullTags brings the server's tag changes down (step 5 of a pull), with
// those changed here too for the names reset holds true for. Each change is made with
// local.ChangeTag, which records it as agreed in its transaction after
// checking that the copy's row of the tag is still the one the change was
// computed from. A tag that changed here or in the copy meanwhile makes the
// changes be computed again, at most pullTagRounds times. It returns the
// changes made, one per tag name, where each tag is at the end.
func (s *Service) pullTags(ctx context.Context, log io.Writer, link *ProjectLink, reset func(TagSync) bool) ([]PulledTag, error) {
	made := []PulledTag{}
	record := func(name, to string) {
		for i := range made {
			if made[i].Name == name {
				made[i].VersionID = to
				return
			}
		}
		made = append(made, PulledTag{Name: name, VersionID: to})
	}
	for range pullTagRounds {
		v, err := s.loadView(ctx, link.ProjectID)
		if err != nil {
			return made, err
		}
		if v.link == nil || v.link.ID != link.ID {
			return made, linkRemoved(s.db.WithContext(ctx), link.ProjectID)
		}
		changes, notes := planTags(v, reset)
		stale := false
		for _, ch := range changes {
			err := s.changeTag(ctx, link, ch)
			switch {
			case errors.Is(err, local.ErrTagChanged) || errors.Is(err, errCopyChanged):
				stale = true
				continue
			case err != nil:
				return made, err
			}
			record(ch.name, ch.to)
			switch {
			case ch.from == "":
				fmt.Fprintf(log, "set tag %s on version %s\n", ch.name, local.ShortID(ch.to))
			case ch.to == "":
				fmt.Fprintf(log, "removed tag %s from version %s\n", ch.name, local.ShortID(ch.from))
			default:
				fmt.Fprintf(log, "moved tag %s from version %s to %s\n", ch.name, local.ShortID(ch.from), local.ShortID(ch.to))
			}
		}
		if !stale {
			for _, n := range notes {
				fmt.Fprintln(log, n)
			}
			return made, nil
		}
	}
	return made, fmt.Errorf("the tags changed here or on the server while the pull brought them down, %d times; the versions are pulled; pull again for the tags", pullTagRounds)
}

// changeTag makes one tag change here, and records the tag as agreed in
// the same transaction, when the copy's row of the tag is still ch.row.
func (s *Service) changeTag(ctx context.Context, link *ProjectLink, ch tagChange) error {
	var agreed *string
	if ch.to != "" {
		agreed = &ch.to
	}
	return s.local.ChangeTag(ctx, local.ChangeTagRequest{
		ProjectID: link.ProjectID,
		Name:      ch.name,
		From:      ch.from,
		To:        ch.to,
		Then: func(tx *gorm.DB) error {
			if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
				return err
			}
			var rows []ServerTag
			if err := tx.Where("link_id = ? AND name = ?", link.ID, ch.name).Limit(1).Find(&rows).Error; err != nil {
				return fmt.Errorf("reading the server's tag %q: %w", ch.name, err)
			}
			var row ServerTag
			if len(rows) > 0 {
				row = rows[0]
			}
			if !sameID(row.VersionID, ch.row.VersionID) || !sameID(row.SyncedVersionID, ch.row.SyncedVersionID) {
				return fmt.Errorf("%w: tag %q", errCopyChanged, ch.name)
			}
			return recordTagAgreed(tx, link.ID, ch.name, agreed)
		},
	})
}

// planTags returns the tag changes step 5 of a pull makes on the view, and
// a note for each tag it leaves out of sync: one changed here (unless
// reset holds true for it, as the view has it), one the server has on a version that is
// not on this machine, and one that reset keeps because it is on an
// unpushed version.
func planTags(v *syncView, reset func(TagSync) bool) ([]tagChange, []string) {
	rows := make(map[string]ServerTag, len(v.tags))
	for _, t := range v.tags {
		rows[t.Name] = t
	}
	var changes []tagChange
	var notes []string
	for _, t := range v.tagStates() {
		switch t.State {
		case TagInSync:
			continue
		case TagChangedHere, TagConflict:
			if !reset(t) {
				notes = append(notes, fmt.Sprintf("tag %s was changed here (%s); left as it is: pull with the tags reset to take the server's", t.Name, t.State))
				continue
			}
		}
		ch := tagChange{name: t.Name, from: t.VersionID, row: rows[t.Name]}
		if t.ServerVersionID != "" {
			if _, here := v.here[t.ServerVersionID]; !here {
				notes = append(notes, fmt.Sprintf("tag %s is on version %s on the server, which is not on this machine; left as it is", t.Name, local.ShortID(t.ServerVersionID)))
				continue
			}
			ch.to = t.ServerVersionID
		} else if _, on := v.onServer[t.VersionID]; !on {
			// Only reset gets here: a tag changed on the server only was
			// on a version both sides had.
			notes = append(notes, fmt.Sprintf("tag %s is on version %s, which is not on the server yet; it stays, and a push sends it", t.Name, local.ShortID(t.VersionID)))
			continue
		}
		changes = append(changes, ch)
	}
	return changes, notes
}
