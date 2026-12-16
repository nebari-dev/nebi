package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
)

// syncJobTypes are the job types of which one at a time may be pending or
// running for a project: a push, pull, rebase or reset makes the project
// busy for another (ErrProjectBusy in the SDK surface of
// https://github.com/nebari-dev/nebi/issues/733). Any other job, such as an
// install or a solve, makes a push or a pull wait its turn instead.
var syncJobTypes = []jobs.Type{jobs.TypePush, jobs.TypePull, jobs.TypeRebase, jobs.TypeResetToServer}

// maxPublicationsPerPush is the most publication records one push or first
// push of a version carries: the spec's maxItems of a pushed version's
// publications (core.MaxPublicationsPerPush on the server). A version with
// more is pushed with the first of them, and the others are set one at a
// time after it (splitPublications).
const maxPublicationsPerPush = 100

// splitPublications splits the publication records of a version into those
// its push carries, at most maxPublicationsPerPush, and the rest, which the
// push sets one at a time once the version is on the server.
func splitPublications(refs []PublishedRef) (with, after []PublishedRef) {
	if len(refs) <= maxPublicationsPerPush {
		return refs, nil
	}
	return refs[:maxPublicationsPerPush], refs[maxPublicationsPerPush:]
}

// PushRequest asks for a push of a project's versions to the connected
// server.
type PushRequest struct {
	ProjectID uuid.UUID
	// VersionID is the version to push: a version ID, a unique prefix of
	// one, or a tag. Empty means the newest version on this machine when
	// the push is asked for.
	VersionID string
	// ServerName names the server project on a first push. Empty means
	// the local project's name. On a project that is linked already it
	// must be empty or the server project's name.
	ServerName string
	// OverwriteTags confirms sending tag changes that conflict with a
	// change on the server.
	OverwriteTags bool
	// OverwriteTagsSeen, when OverwriteTags is false, confirms sending
	// only these conflicting tag changes, each while the tag is still
	// where the caller saw it, here and on the server: the ones the user
	// agreed to overwrite. Any other conflict the push meets, a tag moved
	// on the server after the caller asked included, fails it with a
	// *TagConflictError before anything is sent.
	OverwriteTagsSeen []TagSeen
}

// PushCheck is what a push would do, for a caller that has to ask first.
type PushCheck struct {
	CreatesProject bool     `json:"creates_project"`
	Versions       []string `json:"versions"` // IDs that would be pushed, oldest first
	// TagChanges are the tag changes that would be sent, each with where
	// the tag is here and on the server ("" for no version). Never nil.
	TagChanges []TagSync `json:"tag_changes"`
	// TagConflicts are those of TagChanges that also changed on the
	// server: a push without OverwriteTags fails with ErrTagConflict.
	// Never nil.
	TagConflicts []TagSync `json:"tag_conflicts"`
	// PublicationChanges counts the publication records that would be
	// set or removed.
	PublicationChanges int `json:"publication_changes"`
	// Missing is not empty when the push would be refused with
	// ErrNotLatest. Never nil.
	Missing []MissingVersion `json:"missing"`
}

// pushPlan is what a push sends, computed from this machine's versions and
// the copy of the server's line (https://github.com/nebari-dev/nebi/issues/733,
// "Push", steps 1 to 3).
type pushPlan struct {
	view *syncView
	// link is the project's link to the connected server; nil on a first
	// push, which creates the server project.
	link *ProjectLink
	// target is the version pushed.
	target string
	// chain is target and every version it is based on that is not on the
	// server, oldest first. On a first push it is the whole chain up to
	// target.
	chain []local.ProjectVersionSummary
	// tagChanges are the tags to set, move or remove on the server, and
	// conflicts those of them that changed on the server too.
	tagChanges, conflicts []TagSync
	// pubsWith are the publication records that go with a version of the
	// chain, by version ID; pubsSet are the records to set on versions
	// that are on the server; pubsRemove the records this machine sent
	// that are no longer published here.
	pubsWith   map[string][]PublishedRef
	pubsSet    []PublishedRef
	pubsRemove []ServerPublication
	// missing is not empty when the push would be refused: the oldest
	// version of the chain is not based on the server's latest.
	missing []MissingVersion
}

// publicationChanges counts the publication records the plan sets or
// removes.
func (p *pushPlan) publicationChanges() int {
	n := len(p.pubsSet) + len(p.pubsRemove)
	for _, refs := range p.pubsWith {
		n += len(refs)
	}
	return n
}

// refusal is the error a push of the plan fails with before it sends
// anything: ErrNotLatest, a *TagConflictError naming the conflicts
// overwrite does not confirm, or ErrNothingToPush.
func (p *pushPlan) refusal(host string, overwrite func(TagSync) bool) error {
	var refused []TagSync
	for _, t := range p.conflicts {
		if !overwrite(t) {
			refused = append(refused, t)
		}
	}
	switch {
	case len(p.missing) > 0:
		return &NotLatestError{Host: host, LatestVersionID: deref(p.view.serverLatest()), Missing: p.missing, MissingCount: len(p.missing)}
	case len(refused) > 0:
		return &TagConflictError{Tags: refused}
	case len(p.chain) == 0 && len(p.tagChanges) == 0 && p.publicationChanges() == 0:
		return ErrNothingToPush
	}
	return nil
}

// check is the plan as CheckPush returns it.
func (p *pushPlan) check() *PushCheck {
	out := &PushCheck{
		CreatesProject:     p.link == nil,
		Versions:           make([]string, len(p.chain)),
		TagChanges:         append([]TagSync{}, p.tagChanges...),
		TagConflicts:       append([]TagSync{}, p.conflicts...),
		PublicationChanges: p.publicationChanges(),
		Missing:            append([]MissingVersion{}, p.missing...),
	}
	for i, v := range p.chain {
		out.Versions[i] = v.ID
	}
	return out
}

// pushJob is what Push hands its job.
// PushResult is the result of a completed push job (jobs.ReportResult):
// what the push changed on the server, as the server answered it, so a
// client says what happened rather than what the check before it
// expected.
type PushResult struct {
	// CreatedProject is true when the push created the server project
	// with its first version.
	CreatedProject bool `json:"created_project"`
	// LinkedProject is true when a first push found that the server has a
	// project of that name whose first version is this project's, such as
	// one an earlier push made whose answer was lost, and linked to it
	// rather than creating one.
	LinkedProject bool `json:"linked_project"`
	// Pushed are the full IDs of the versions the server took, oldest
	// first. A version the server had already is not among them.
	Pushed []string `json:"pushed"`
	// Tags are the tag changes the server took, in the order they were
	// sent.
	Tags []PushedTag `json:"tags"`
	// PublicationsSet is the number of publication records the server
	// took, with a version or on their own.
	PublicationsSet int `json:"publications_set"`
	// PublicationsRemoved is the number of publication records the push
	// removed from the server.
	PublicationsRemoved int `json:"publications_removed"`
}

// PushedTag is a tag change a push made on the server.
type PushedTag struct {
	Name string `json:"name"`
	// VersionID is the full ID of the version the tag is on now; empty
	// when the push removed it.
	VersionID string `json:"version_id"`
}

type pushJob struct {
	projectID uuid.UUID
	// versionID is the resolved ID of the version asked for, or of the
	// newest when the push was asked for; "" only for a project with no
	// version, which the job refuses. The job brings the server up to it,
	// and carries it as its VersionID from its submission on.
	versionID string
	// serverName is PushRequest.ServerName.
	serverName string
	// overwrite says of a conflicting tag change whether to send it.
	overwrite func(TagSync) bool
	// url is the connection's URL when the push was asked for. The job
	// pushes nowhere else.
	url string
}

// CheckPush refreshes the project's copy of the server's line and reports
// what Push would do: steps 1 to 3 of a push. It changes nothing on the
// server. A project that is not linked to the connected server is not
// refreshed: its push would create the server project.
//
// It returns ErrNotConnected, ErrAuthExpired and ErrUnreachable from the
// connection, local.ErrNotFound for an unknown project or version,
// local.ErrAmbiguousVersion for a prefix of several, local.ErrInvalidName
// for a server name that breaks the project name rule, local.ErrInvalidRequest
// for a server name on a project that is linked already, and the errors of
// Refresh.
func (s *Service) CheckPush(ctx context.Context, req PushRequest) (*PushCheck, error) {
	if s.local == nil {
		return nil, errNoLocal
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	job, err := s.preparePush(ctx, c, req)
	if err != nil {
		return nil, err
	}
	plan, err := s.planPush(ctx, c, job.projectID, job.versionID, true)
	if err != nil {
		return nil, err
	}
	return plan.check(), nil
}

// Push submits a push job of the project and returns it
// (https://github.com/nebari-dev/nebi/issues/733, "Push").
//
// The job refreshes the copy of the server's line, then sends the version
// asked for (or the newest when the push is asked for, which the job
// names as its VersionID from its submission on) and every version it is
// based on that is not
// on the server, oldest first, one request each, and records each version
// the server accepted in the copy in a transaction of its own. A project
// with no link on the connected server gets a server project, created with
// the first of them, and the link. Then it sends the tag changes and the
// publication records. A push that stops halfway is not undone: the next
// one sends the rest, and a version sent again changes nothing.
//
// The job waits its turn behind the project's other jobs, such as an
// install. The job fails with a *NotLatestError (ErrNotLatest) when the
// versions do not build on the server's latest, before or while it sends
// them (ErrNotLatest alone when the server's refusal names no version
// this machine lacks and the copy cannot be refreshed to read the rest);
// with a *TagConflictError (ErrTagConflict) when a tag changed here
// and on the server and OverwriteTags is false, before anything is sent,
// or for a tag the server refused after the versions went through; with
// ErrNothingToPush, ErrServerNameTaken, ErrVersionRejected,
// ErrServerProjectGone, ErrForbidden, and the connection's errors. No
// error undoes what the server accepted, and every one leaves the copy as
// the server last answered.
//
// Push itself returns ErrNotConnected and ErrAuthExpired from the
// connection, local.ErrNotFound for an unknown project or version,
// local.ErrAmbiguousVersion, local.ErrInvalidName and
// local.ErrInvalidRequest as CheckPush does, and a *local.BusyError
// (local.ErrProjectBusy) while a push, pull, rebase or reset of the project
// is pending or running.
// It makes no network call.
func (s *Service) Push(ctx context.Context, req PushRequest) (*jobs.Job, error) {
	if s.local == nil {
		return nil, errNoLocal
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	job, err := s.preparePush(ctx, c, req)
	if err != nil {
		return nil, err
	}
	return s.local.SubmitUnlessBusy(ctx, req.ProjectID, syncJobTypes, func() (*local.IdleJob, error) {
		return &local.IdleJob{
			Type: jobs.TypePush,
			Run: func(ctx context.Context, log io.Writer) error {
				return s.runPush(ctx, log, job)
			},
			VersionID: job.versionID,
		}, nil
	})
}

// preparePush checks a push request against this machine, with no network
// call, and resolves the version it names.
func (s *Service) preparePush(ctx context.Context, c *apiClient, req PushRequest) (*pushJob, error) {
	job := &pushJob{projectID: req.ProjectID, serverName: req.ServerName, overwrite: tagChoice(req.OverwriteTags, req.OverwriteTagsSeen), url: c.conn.URL}
	if req.VersionID != "" {
		// Resolved among the versions here and on the server, as every
		// reference to a version is: one on the server only is refused.
		id, err := s.ResolveHere(ctx, req.ProjectID, req.VersionID)
		if err != nil {
			return nil, err
		}
		job.versionID = id
	} else {
		// No version means the newest when the push is asked for, not when
		// the job runs: a job that waits behind another, such as a
		// create_version, still pushes the version it names from its
		// submission on.
		versions, err := s.local.ListVersions(ctx, req.ProjectID)
		if err != nil {
			return nil, err
		}
		if len(versions) > 0 {
			job.versionID = versions[0].ID
		}
	}
	link, err := linkOn(s.db.WithContext(ctx), req.ProjectID, c.conn.URL)
	if err != nil {
		return nil, err
	}
	if link != nil {
		if req.ServerName != "" && req.ServerName != link.ServerProjectName {
			return nil, fmt.Errorf("%w: the project is linked to %s on %s already; a server name is only for a first push",
				local.ErrInvalidRequest, link.ServerProjectName, c.host)
		}
		return job, nil
	}
	name, err := s.serverName(ctx, req.ProjectID, req.ServerName)
	if err != nil {
		return nil, err
	}
	return job, local.CheckNameFormat(name)
}

// serverName is the name of the server project a first push creates:
// name, or the local project's name when name is empty.
func (s *Service) serverName(ctx context.Context, projectID uuid.UUID, name string) (string, error) {
	if name != "" {
		return name, nil
	}
	names, err := s.local.ProjectNames(ctx, []uuid.UUID{projectID})
	if err != nil {
		return "", err
	}
	if names[projectID] == "" {
		return "", fmt.Errorf("%w: project %s", local.ErrNotFound, projectID)
	}
	return names[projectID], nil
}

// planPush computes what a push of the project sends: the version
// versionID ("" for the newest) and the rest of the plan (see pushPlan).
// With refresh set, a linked project's copy of the server's line is
// refreshed first.
func (s *Service) planPush(ctx context.Context, c *apiClient, projectID uuid.UUID, versionID string, refresh bool) (*pushPlan, error) {
	link, err := linkOn(s.db.WithContext(ctx), projectID, c.conn.URL)
	if err != nil {
		return nil, err
	}
	if link != nil && refresh {
		if err := s.refreshLink(ctx, c, link); err != nil {
			return nil, err
		}
	}
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if v.link == nil && link != nil {
		return nil, linkRemoved(s.db.WithContext(ctx), projectID)
	}
	p := &pushPlan{view: v, link: v.link, target: versionID, pubsWith: map[string][]PublishedRef{}}
	if len(v.versions) == 0 {
		return nil, fmt.Errorf("%w: project %s", local.ErrNoVersions, projectID)
	}
	if p.target == "" {
		p.target = v.versions[0].ID
	}
	at, ok := v.here[p.target]
	if !ok {
		return nil, fmt.Errorf("%w: version %s of project %s", local.ErrNotFound, local.ShortID(p.target), projectID)
	}
	// versions is the chain newest first, so the versions from target to
	// the end are target and its bases, back to the first version.
	inChain := map[string]bool{}
	for i := at; i < len(v.versions); i++ {
		if _, on := v.onServer[v.versions[i].ID]; on {
			break
		}
		p.chain = append([]local.ProjectVersionSummary{v.versions[i]}, p.chain...)
		inChain[v.versions[i].ID] = true
	}

	refs, err := s.publishedRefs(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if p.link == nil {
		// A first push: the server project does not exist yet, so every
		// tag and every publication record on a version of the chain goes
		// up, and none can conflict.
		for _, pv := range p.chain {
			for _, name := range pv.Tags {
				if name != local.LatestTag {
					p.tagChanges = append(p.tagChanges, TagSync{Name: name, State: TagChangedHere, VersionID: pv.ID})
				}
			}
		}
		for _, r := range refs {
			if inChain[r.VersionID] {
				p.pubsWith[r.VersionID] = append(p.pubsWith[r.VersionID], r)
			}
		}
		return p, nil
	}

	if len(p.chain) > 0 && !sameID(p.chain[0].BaseVersionID, v.serverLatest()) {
		if p.missing, err = s.missing(ctx, v); err != nil {
			return nil, err
		}
	}
	for _, t := range v.tagStates() {
		if t.State != TagChangedHere && t.State != TagConflict {
			continue
		}
		// A tag removed here, or on a version that is on the server or is
		// pushed now. A tag on an unpushed version that this push leaves
		// out goes up with its version.
		_, on := v.onServer[t.VersionID]
		if t.VersionID != "" && !on && !inChain[t.VersionID] {
			continue
		}
		p.tagChanges = append(p.tagChanges, t)
		if t.State == TagConflict {
			p.conflicts = append(p.conflicts, t)
		}
	}
	set, remove := v.publicationChanges(refs)
	for _, r := range set {
		switch _, on := v.onServer[r.VersionID]; {
		case inChain[r.VersionID]:
			p.pubsWith[r.VersionID] = append(p.pubsWith[r.VersionID], r)
		case on:
			p.pubsSet = append(p.pubsSet, r)
		}
	}
	p.pubsRemove = remove
	return p, nil
}

// runPush is the body of a push job.
func (s *Service) runPush(ctx context.Context, log io.Writer, job *pushJob) error {
	c, err := s.connected(ctx)
	if err != nil {
		return err
	}
	if c.conn.URL != job.url {
		return fmt.Errorf("%w: the connection changed after the push was asked for", ErrNotConnected)
	}
	jobs.ReportStage(ctx, "refresh")
	plan, err := s.planPush(ctx, c, job.projectID, job.versionID, true)
	if err != nil {
		return err
	}
	if err := plan.refusal(c.host, job.overwrite); err != nil {
		return err
	}
	res := &PushResult{Pushed: []string{}, Tags: []PushedTag{}}
	if plan.link == nil {
		name, err := s.serverName(ctx, job.projectID, job.serverName)
		if err != nil {
			return err
		}
		defer s.refreshListAfterFirstPush(ctx, log, res)
		if err := s.firstPush(ctx, c, log, job.projectID, name, plan, res); err != nil {
			return err
		}
		// The rest is an ordinary push to the project the first push made,
		// whose copy firstPush has read.
		if plan, err = s.planPush(ctx, c, job.projectID, plan.target, false); err != nil {
			return err
		}
		switch err := plan.refusal(c.host, job.overwrite); {
		case errors.Is(err, ErrNothingToPush):
			return jobs.ReportResult(ctx, res)
		case err != nil:
			return err
		}
	}
	if err := s.sendPlan(ctx, c, log, plan, job.overwrite, res); err != nil {
		return err
	}
	return jobs.ReportResult(ctx, res)
}

// firstPush creates the server project with the first version of the
// plan's chain and its publication records, records the link, and reads
// the new project's line, tags and records into the copy.
//
// A first push whose answer was lost is sent again by the next push, which
// finds no link: the server answers it 200 with the project it created,
// and no second project is made. When the answer arrived, the link is
// recorded even if the job was cancelled meanwhile.
func (s *Service) firstPush(ctx context.Context, c *apiClient, log io.Writer, projectID uuid.UUID, name string, plan *pushPlan, res *PushResult) error {
	jobs.ReportStage(ctx, "create_project")
	first := plan.chain[0]
	// Records past the most a push carries are not sent here: the plan made
	// after the first push finds them missing from the copy and sets them.
	refs, _ := splitPublications(plan.pubsWith[first.ID])
	body, err := s.pushBody(ctx, projectID, first.ID, refs)
	if err != nil {
		return err
	}
	resp, err := c.api.CreateProjectWithResponse(ctx, serverapi.CreateProjectRequest{Name: name, Version: *body})
	if err := c.check(resp, err); err != nil {
		return createError(err, name, first.ID)
	}
	proj, created := resp.JSON201, true
	if proj == nil {
		proj, created = resp.JSON200, false
	}
	if proj == nil {
		return fmt.Errorf("%w: %s did not answer in the shape the API defines", ErrUnsupportedServer, c.host)
	}
	if err := checkCreated(ctx, c, name, first.ID, proj, created); err != nil {
		return err
	}
	// Bookkeeping: the server project exists now, so the link is recorded
	// whether or not the job's context has ended.
	var link *ProjectLink
	err = s.db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		var err error
		link, err = createLink(tx, newLink{ProjectID: projectID, ServerURL: c.conn.URL, ServerProjectID: proj.ID, ServerProjectName: proj.Name}, s.now())
		if err != nil || !created {
			// A 200 wrote none of the records: the rest of the push sets
			// those the server lacks, and those it has from the lost
			// first attempt (publicationChanges), which marks them as
			// sent here.
			return err
		}
		// The records went in with the version. The refresh below reads
		// them, and keeps SentHere on each.
		for _, r := range refs {
			err := putPublication(tx, ServerPublication{
				LinkID: link.ID, Host: r.Host, Repository: r.Repository, Tag: r.Tag, VersionID: first.ID, Digest: r.Digest,
				ReportedBy: proj.LatestVersion.PushedBy.Username, ReportedAt: proj.LatestVersion.PushedAt.UTC(), SentHere: true,
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if created {
		res.CreatedProject = true
		res.Pushed = append(res.Pushed, first.ID)
		res.PublicationsSet += len(refs)
		fmt.Fprintf(log, "created project %s on %s with version %s\n", proj.Name, c.host, local.ShortID(first.ID))
	} else {
		res.LinkedProject = true
		fmt.Fprintf(log, "project %s on %s already has version %s; linked to it\n", proj.Name, c.host, local.ShortID(first.ID))
	}
	jobs.ReportStage(ctx, "refresh")
	return s.refreshLink(ctx, c, link)
}

// refreshListAfterFirstPush refreshes the copy of the server project list
// at the end of a push that made a link, whether or not the rest of the
// push succeeded: the server project exists either way, and the list
// gains it (assumption 36 of https://github.com/nebari-dev/nebi/issues/734)
// with the latest version the push left. The push does not depend on it.
func (s *Service) refreshListAfterFirstPush(ctx context.Context, log io.Writer, res *PushResult) {
	if !res.CreatedProject && !res.LinkedProject {
		return
	}
	if err := s.refreshProjects(ctx); err != nil {
		fmt.Fprintf(log, "the server project list was not refreshed: %v\n", err)
	}
}

// checkCreated checks the server's answer to a first push of the version
// firstID under name, before a link is made to the project it names: the
// project has that name and an ID of the spec's form, and its first
// version is firstID. A 201 says so with its latest version. A 200 is the
// project as it is now: it says so when the project holds one version, and
// the first version of its line is read otherwise. An answer the spec rules
// out is ErrUnsupportedServer.
func checkCreated(ctx context.Context, c *apiClient, name, firstID string, proj *serverapi.Project, created bool) error {
	wrong := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s answered the first push of version %s as project %s with %s",
			ErrUnsupportedServer, c.host, local.ShortID(firstID), name, fmt.Sprintf(format, args...))
	}
	if proj.Name != name {
		return wrong("a project named %q", proj.Name)
	}
	if _, err := uuid.Parse(proj.ID); err != nil {
		return wrong("the project ID %q", proj.ID)
	}
	switch {
	case proj.LatestVersion.ID == firstID && (created || proj.VersionCount == 1):
		return nil
	case created:
		return wrong("version %s", local.ShortID(proj.LatestVersion.ID))
	}
	one := 1
	resp, err := c.api.ListVersionsWithResponse(ctx, proj.ID, &serverapi.ListVersionsParams{Limit: &one})
	got, err := decoded(c, resp, err, func() *serverapi.VersionList { return resp.JSON200 })
	if err != nil {
		return err
	}
	if len(got.Versions) == 0 || got.Versions[0].ID != firstID || got.Versions[0].BaseVersionID != nil {
		return wrong("a line that does not start with it")
	}
	return nil
}

// sendPlan sends the plan of a linked project: its versions, then its tag
// changes, then its publication records (steps 4 to 7 of a push).
func (s *Service) sendPlan(ctx context.Context, c *apiClient, log io.Writer, plan *pushPlan, overwrite func(TagSync) bool, res *PushResult) error {
	link := plan.link
	later := append([]PublishedRef{}, plan.pubsSet...)
	// sameFiles is the newest version on the server with each content
	// hash: a version with the same files is still pushed, and the log
	// says so (https://github.com/nebari-dev/nebi/issues/733, "Push").
	sameFiles := map[string]string{}
	for _, sv := range plan.view.line {
		sameFiles[sv.ContentHash] = sv.ID
	}
	for i, v := range plan.chain {
		jobs.ReportStage(ctx, "push_versions")
		// Records past the most a push carries are set after the tags, as
		// those of a version already on the server are. A push that stops
		// before them leaves them out of the copy, so the next push sets
		// them.
		refs, rest := splitPublications(plan.pubsWith[v.ID])
		body, err := s.pushBody(ctx, link.ProjectID, v.ID, refs)
		if err != nil {
			return err
		}
		resp, err := c.api.PushVersionWithResponse(ctx, link.ServerProjectID, *body)
		if err := c.check(resp, err); err != nil {
			var se *ServerError
			if errors.As(err, &se) && se.Status == http.StatusConflict && se.Code == string(serverapi.ErrorCodeNotLatest) {
				return s.notLatest(ctx, c, log, link, se)
			}
			return s.pushError(ctx, link, v.ID, err)
		}
		got, created := resp.JSON201, true
		if got == nil {
			got, created = resp.JSON200, false
		}
		if got == nil || got.ID != v.ID {
			return fmt.Errorf("%w: %s did not answer the push of version %s with it", ErrUnsupportedServer, c.host, local.ShortID(v.ID))
		}
		if !created {
			// A version that was in the line already changes nothing on
			// the server, its records included: they go on their own.
			later = append(later, refs...)
			refs = nil
		}
		later = append(later, rest...)
		if err := s.recordPushed(ctx, c, link, serverVersionOf(*got), refs); err != nil {
			return err
		}
		if created {
			res.Pushed = append(res.Pushed, v.ID)
			res.PublicationsSet += len(refs)
		}
		note := ""
		if same, ok := sameFiles[v.ContentHash]; ok && same != v.ID {
			note = fmt.Sprintf("; it has the same files as version %s on the server", local.ShortID(same))
		}
		sameFiles[v.ContentHash] = v.ID
		fmt.Fprintf(log, "pushed version %s (%d of %d)%s\n", local.ShortID(v.ID), i+1, len(plan.chain), note)
	}

	var conflicts []TagSync
	for _, t := range plan.tagChanges {
		jobs.ReportStage(ctx, "push_tags")
		refused, err := s.sendTag(ctx, c, log, link, t, t.State == TagConflict && overwrite(t))
		if err != nil {
			return err
		}
		if refused != nil {
			conflicts = append(conflicts, *refused)
			continue
		}
		res.Tags = append(res.Tags, PushedTag{Name: t.Name, VersionID: t.VersionID})
	}

	var failed []error
	for _, r := range later {
		jobs.ReportStage(ctx, "push_publications")
		if err := s.setPublication(ctx, c, log, link, r); err != nil {
			if !recordRefused(err) {
				return err
			}
			failed = append(failed, err)
			continue
		}
		res.PublicationsSet++
	}
	for _, p := range plan.pubsRemove {
		jobs.ReportStage(ctx, "push_publications")
		if err := s.removePublication(ctx, c, log, link, p); err != nil {
			if !recordRefused(err) {
				return err
			}
			failed = append(failed, err)
			continue
		}
		res.PublicationsRemoved++
	}

	if len(conflicts) == 0 && len(failed) == 0 {
		return nil
	}
	// The server refused a tag or a record because it differs from the
	// copy: read it again, so the tag states show where the server has
	// each.
	if err := s.refreshLink(ctx, c, link); err != nil {
		fmt.Fprintf(log, "the copy of the server's line was not refreshed: %v\n", err)
	}
	if len(conflicts) > 0 {
		failed = append([]error{&TagConflictError{Tags: conflicts}}, failed...)
	}
	return errors.Join(failed...)
}

// pushBody is the request that pushes the version id of the project, with
// the publication records refs.
func (s *Service) pushBody(ctx context.Context, projectID uuid.UUID, id string, refs []PublishedRef) (*serverapi.PushVersionRequest, error) {
	v, err := s.local.ResolveVersion(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	body := &serverapi.PushVersionRequest{
		ID:            v.ID,
		BaseVersionID: v.BaseVersionID,
		Manifest:      v.Manifest,
		Lock:          v.Lock,
		ContentHash:   v.ContentHash,
		Author:        v.Author,
		Description:   v.Description,
		CreatedAt:     v.CreatedAt.UTC(),
	}
	for _, r := range refs {
		body.Publications = append(body.Publications, serverapi.PublicationReference{Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest})
	}
	return body, nil
}

// recordPushed records in the copy, in a transaction of its own, a version
// the server accepted, and the publication records that went with it. It
// is bookkeeping of what the server holds now, so it runs whether or not
// the job's context has ended.
//
// The version goes after its base in the copy, through applyLine with
// after, which adds nothing and removes nothing when a refresh recorded it
// already, and keeps the versions a refresh recorded after it (see
// "Writing the copy" in link.go). A version with no base is the first of
// the server's line, which the copy of a linked project holds already.
// When the copy does not hold the base, or holds another version after it,
// the copy is behind the server: it is refreshed, and the version recorded
// again.
func (s *Service) recordPushed(ctx context.Context, c *apiClient, link *ProjectLink, sv ServerVersion, refs []PublishedRef) error {
	bctx := context.WithoutCancel(ctx)
	record := func() error {
		return s.db.WithContext(bctx).Transaction(func(tx *gorm.DB) error {
			current, err := linkByID(tx, link.ID)
			if err != nil {
				return err
			}
			if current == nil {
				return linkRemoved(tx, link.ProjectID)
			}
			*link = *current
			if sv.BaseVersionID != nil {
				if _, err := applyLine(tx, link, sv.BaseVersionID, []ServerVersion{sv}); err != nil {
					return err
				}
			} else {
				var n int64
				if err := tx.Model(&ServerVersion{}).Where("link_id = ? AND id = ? AND base_version_id IS NULL", link.ID, sv.ID).Count(&n).Error; err != nil {
					return fmt.Errorf("reading the copy of the server's line: %w", err)
				}
				if n == 0 {
					return fmt.Errorf("%w: it does not start with version %s", errCopyChanged, local.ShortID(sv.ID))
				}
			}
			for _, r := range refs {
				err := putPublication(tx, ServerPublication{
					LinkID: link.ID, Host: r.Host, Repository: r.Repository, Tag: r.Tag, VersionID: sv.ID, Digest: r.Digest,
					ReportedBy: sv.PushedBy, ReportedAt: sv.PushedAt, SentHere: true,
				})
				if err != nil {
					return err
				}
			}
			return nil
		})
	}
	err := record()
	if !errors.Is(err, errCopyChanged) {
		return err
	}
	if err := s.refreshLink(bctx, c, link); err != nil {
		return err
	}
	return record()
}

// notLatest is the error of a push the server refused as not_latest: its
// line moved after the refresh. The copy is refreshed so the sync state
// shows what is missing, and the error carries the missing versions with
// what changed in each. When the refresh fails, it carries the versions
// the server named that are not on this machine, without what changed:
// at most 100 of them, the first first, with the server's count of them
// all, less those it named that are here, in MissingCount (an upper bound
// when MissingCountAtMost is set).
func (s *Service) notLatest(ctx context.Context, c *apiClient, log io.Writer, link *ProjectLink, se *ServerError) error {
	err := s.refreshLink(ctx, c, link)
	if err == nil {
		var v *syncView
		if v, err = s.loadView(ctx, link.ProjectID); err == nil {
			var missing []MissingVersion
			if missing, err = s.missing(ctx, v); err == nil && len(missing) > 0 {
				return &NotLatestError{Host: c.host, LatestVersionID: deref(v.serverLatest()), Missing: missing, MissingCount: len(missing)}
			}
		}
	}
	if err != nil {
		fmt.Fprintf(log, "the copy of the server's line was not refreshed: %v\n", err)
	}
	var details serverapi.NotLatestDetails
	if raw, jerr := json.Marshal(se.Details); jerr == nil {
		_ = json.Unmarshal(raw, &details)
	}
	if len(details.Missing) == 0 {
		return fmt.Errorf("%w: %s refused the push as not_latest and named no missing version", ErrUnsupportedServer, c.host)
	}
	// With base_in_line false the list starts at the first version of the
	// line, which this machine may have.
	versions, err := s.local.ListVersions(ctx, link.ProjectID)
	if err != nil {
		return err
	}
	here := make(map[string]bool, len(versions))
	for _, v := range versions {
		here[v.ID] = true
	}
	out := &NotLatestError{Host: c.host, LatestVersionID: details.LatestVersionID, Missing: []MissingVersion{}}
	for _, mv := range details.Missing {
		if !here[mv.ID] {
			out.Missing = append(out.Missing, MissingVersion{ServerVersion: serverVersionOf(mv), Added: []string{}, Removed: []string{}, Changed: []string{}})
		}
	}
	listedHere := len(details.Missing) - len(out.Missing)
	out.MissingCount = max(details.MissingCount, len(details.Missing)) - listedHere
	out.MissingCountAtMost = out.MissingCount > len(out.Missing) && (!details.BaseInLine || listedHere > 0)
	if len(out.Missing) == 0 {
		return fmt.Errorf("%w: %s refused the push, and has no version this machine lacks among those it named; the copy of its line could not be refreshed to read the rest: push again",
			ErrNotLatest, c.host)
	}
	return out
}

// sendTag sets, moves or removes one tag on the server, with the version
// the copy has it on as the expected version, or with overwrite. A tag the
// server wrote, or removed, is recorded as agreed. A tag the server refused
// as tag_conflict is returned with where the server has it; any other
// failure is the error.
func (s *Service) sendTag(ctx context.Context, c *apiClient, log io.Writer, link *ProjectLink, t TagSync, overwrite bool) (*TagSync, error) {
	var expected *string
	if t.ServerVersionID != "" {
		expected = &t.ServerVersionID
	}
	var agreed *string
	if t.VersionID == "" {
		params := &serverapi.DeleteTagParams{ExpectedVersionID: expected}
		if overwrite {
			params.Overwrite = &overwrite
		}
		resp, err := c.api.DeleteTagWithResponse(ctx, link.ServerProjectID, t.Name, params)
		if err := c.check(resp, err); err != nil {
			return tagRefused(t, err, func(err error) error { return s.writeError(ctx, link, err) })
		}
		fmt.Fprintf(log, "removed tag %s\n", t.Name)
	} else {
		resp, err := c.api.SetTagWithResponse(ctx, link.ServerProjectID, t.Name,
			serverapi.SetTagRequest{VersionID: t.VersionID, ExpectedVersionID: expected, Overwrite: overwrite})
		got, err := decoded(c, resp, err, func() *serverapi.TagWriteResult { return resp.JSON200 })
		if err != nil {
			return tagRefused(t, err, func(err error) error { return s.writeError(ctx, link, err) })
		}
		if got.VersionID != t.VersionID {
			return nil, fmt.Errorf("%w: %s put tag %s on version %s, not %s", ErrUnsupportedServer, c.host, t.Name, local.ShortID(got.VersionID), local.ShortID(t.VersionID))
		}
		agreed = &got.VersionID
		fmt.Fprintf(log, "set tag %s on version %s\n", t.Name, local.ShortID(got.VersionID))
	}
	err := s.db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
			return err
		}
		return recordTagAgreed(tx, link.ID, t.Name, agreed)
	})
	return nil, err
}

// tagRefused returns the tag with where the server has it when err is the
// server's tag_conflict, and other errors through mapErr.
func tagRefused(t TagSync, err error, mapErr func(error) error) (*TagSync, error) {
	var se *ServerError
	if !errors.As(err, &se) || se.Status != http.StatusConflict || se.Code != string(serverapi.ErrorCodeTagConflict) {
		return nil, mapErr(err)
	}
	refused := t
	refused.State = TagConflict
	refused.ServerVersionID = ""
	var details serverapi.TagConflictDetails
	if raw, jerr := json.Marshal(se.Details); jerr == nil && json.Unmarshal(raw, &details) == nil && details.Tag != nil {
		refused.ServerVersionID = details.Tag.VersionID
	}
	return &refused, nil
}

// setPublication sets the record of a reference on the server, and records
// it in the copy as sent here.
func (s *Service) setPublication(ctx context.Context, c *apiClient, log io.Writer, link *ProjectLink, r PublishedRef) error {
	resp, err := c.api.SetPublicationWithResponse(ctx, link.ServerProjectID, serverapi.SetPublicationRequest{
		VersionID: r.VersionID, Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest,
	})
	got, err := decoded(c, resp, err, func() *serverapi.Publication { return resp.JSON200 })
	if err != nil {
		return s.writeError(ctx, link, fmt.Errorf("publication record %s/%s:%s: %w", r.Host, r.Repository, r.Tag, err))
	}
	// The answer is recorded as sent here, which a later push may remove:
	// it must be the record that was sent.
	if got.Host != r.Host || got.Repository != r.Repository || got.Tag != r.Tag || got.VersionID != r.VersionID || got.Digest != r.Digest {
		return fmt.Errorf("%w: %s answered the publication record %s/%s:%s of version %s (%s) with %s/%s:%s of version %s (%s)",
			ErrUnsupportedServer, c.host, r.Host, r.Repository, r.Tag, local.ShortID(r.VersionID), r.Digest,
			got.Host, got.Repository, got.Tag, local.ShortID(got.VersionID), got.Digest)
	}
	pub := serverPublicationOf(*got)
	pub.LinkID, pub.SentHere = link.ID, true
	err = s.db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
			return err
		}
		return putPublication(tx, pub)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "recorded publication %s/%s:%s of version %s\n", r.Host, r.Repository, r.Tag, local.ShortID(r.VersionID))
	return nil
}

// removePublication removes the record of a reference this machine sent
// from the server and from the copy.
func (s *Service) removePublication(ctx context.Context, c *apiClient, log io.Writer, link *ProjectLink, p ServerPublication) error {
	resp, err := c.api.DeletePublicationWithResponse(ctx, link.ServerProjectID, &serverapi.DeletePublicationParams{Host: p.Host, Repository: p.Repository, Tag: p.Tag})
	if err := c.check(resp, err); err != nil {
		return s.writeError(ctx, link, fmt.Errorf("publication record %s/%s:%s: %w", p.Host, p.Repository, p.Tag, err))
	}
	err = s.db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		if err := requireLink(tx, link.ID, link.ProjectID); err != nil {
			return err
		}
		return removePublication(tx, link.ID, p.Host, p.Repository, p.Tag)
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "removed publication record %s/%s:%s\n", p.Host, p.Repository, p.Tag)
	return nil
}

// recordRefused reports whether err is the server refusing one publication
// record, as opposed to the push as a whole: the record's version is not
// in its line, or it found the record malformed. The push goes on with the
// other records, and the next push sends it again.
func recordRefused(err error) bool {
	var se *ServerError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return true
	case http.StatusNotFound:
		return se.Details["version_id"] != nil
	}
	return false
}

// pushError maps the error of the push of version id.
func (s *Service) pushError(ctx context.Context, link *ProjectLink, id string, err error) error {
	if rejected := versionRejected(err, id); rejected != nil {
		return rejected
	}
	return s.writeError(ctx, link, err)
}

// createError maps the error of a first push of version id under name.
func createError(err error, name, id string) error {
	var se *ServerError
	if !errors.As(err, &se) {
		return err
	}
	switch {
	case se.Status == http.StatusConflict && se.Code == string(serverapi.ErrorCodeNameTaken):
		return fmt.Errorf("%w: %s has a project named %s; push under another name", ErrServerNameTaken, se.Host, name)
	case se.Status == http.StatusUnprocessableEntity && se.Code == string(serverapi.ErrorCodeInvalidName):
		return fmt.Errorf("%w: %s refused the name %s", local.ErrInvalidName, se.Host, name)
	}
	if rejected := versionRejected(err, id); rejected != nil {
		var vr *VersionRejectedError
		if errors.As(rejected, &vr) && vr.Reason == RejectedCreationTime {
			// The first version is the base of every other and there is
			// no link to rebase on: only the server's clock reaching it
			// helps.
			return firstVersionTooNew(vr)
		}
		return rejected
	}
	return err
}

// firstVersionTooNew is the *VersionRejectedError of a first push whose
// first version the server refused for its creation time. A rebase needs a
// link, which a refused first push does not make, and a version recorded
// after it is based on it, so the message says to push again once the
// server's clock is within five minutes of the version's.
func firstVersionTooNew(vr *VersionRejectedError) error {
	return rejected(vr.VersionID, RejectedCreationTime, vr.Host, vr.ServerTime,
		"%s refused version %s, the project's first: it is dated more than five minutes after %s; push again once the server's clock is within five minutes of it, and correct this machine's clock for the versions to come",
		vr.Host, local.ShortID(vr.VersionID), serverClock(vr.ServerTime))
}

// serverClock names the server's clock in a message, with its time when
// the server sent one.
func serverClock(at string) string {
	if at == "" {
		return "the server's clock"
	}
	return "the server's clock (" + at + ")"
}

// versionRejected is ErrVersionRejected for the server's refusal of a
// version's IDs, creation time or files, and nil for any other error.
func versionRejected(err error, id string) error {
	var se *ServerError
	if !errors.As(err, &se) || se.Status != http.StatusUnprocessableEntity {
		return nil
	}
	short := local.ShortID(id)
	switch serverapi.ErrorCode(se.Code) {
	case serverapi.ErrorCodeVersionIDMismatch:
		return rejected(id, RejectedIDMismatch, se.Host, "", "%s refused version %s: its ID or content hash does not match its files", se.Host, short)
	case serverapi.ErrorCodeInvalidVersion:
		return rejected(id, RejectedInvalidFiles, se.Host, "", "%s refused version %s: its pixi.toml does not parse or its pixi.lock is empty", se.Host, short)
	case serverapi.ErrorCodeInvalidCreationTime:
		// The server's time is text from the server: it is kept only when
		// it is a time, written again by this machine.
		at := ""
		if raw, _ := se.Details["server_time"].(string); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				at = t.UTC().Format(time.RFC3339)
			}
		}
		return rejected(id, RejectedCreationTime, se.Host, at, "%s refused version %s: it is dated more than five minutes after %s; correct this machine's clock and rebase",
			se.Host, short, serverClock(at))
	}
	return nil
}
