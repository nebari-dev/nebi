package server

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/contenthash"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// fakeServer is the server side of the versions, tags and publication
// records of https://github.com/nebari-dev/nebi/issues/733, in memory,
// behind the ten operations of apitest.Stub that the spec adds. It follows
// the rules the spec's descriptions state: one line per project that only
// grows, a push accepted only on the latest version (and accepted again,
// changing nothing, when it is in the line already), compare-and-set tag
// writes, one publication record per reference, keyed pages, and the
// refusals not_found, forbidden, not_latest, tag_conflict, name_taken,
// version_id_mismatch, invalid_creation_time, invalid_version,
// invalid_body and invalid_parameter. Like the real server it checks a
// page's limit (1 to 500), ties a cursor to the list it was issued for
// (the project, and for versions the after it was read with), refuses a
// reserved or malformed tag name and an empty publication field, and has
// a role that can view a project but not edit it (viewOnly). It answers
// as the server's handlers do: an after that is not in the line is a 404
// not_found naming the version (VersionNotFoundDetails), a bad field of a
// body a 400 invalid_body with details.field, and a not_latest carries
// latest_version_id, missing (at most 100), missing_count and
// base_in_line. A tag write still answers the TagWriteResult this
// branch's generated code has.
//
// Tests change the server directly through its methods (a teammate's push
// is commit, a tag change setTag), or through the stub, as the client
// does. The push, pull and rebase tests use the write operations as they
// are, and make it refuse what else they need to see refused with
// setRefuse.
type fakeServer struct {
	mu       sync.Mutex
	projects map[string]*fakeProject
	// pageSize caps every page, whatever limit the client asks for.
	pageSize int
	// user is who every request runs as.
	user apigen.UserRef
	now  func() time.Time
	// refuse, when set, runs before each operation, with the operation's
	// name (its operationId), the project ID and the page cursor (nil for
	// the first page or an operation that is not a list). A non-nil
	// refusal is the answer.
	refuse func(op, projectID string, cursor *string) *refusal
	// tamper, when set, changes the files getVersion answers with.
	tamper func(v *apigen.VersionWithFiles)
	// calls counts the operations that ran, by name.
	calls map[string]int
}

// fakeProject is one project on the fake server.
type fakeProject struct {
	id     string
	name   string
	line   []fakeVersion // the first version first
	tags   map[string]apigen.Tag
	pubs   map[publicationKey]apigen.Publication
	denied bool // the user cannot view or edit it
	viewer bool // the user can view it, and not edit it
}

// fakeVersion is a version of a line with its files.
type fakeVersion struct {
	apigen.Version
	manifest, lock string
}

// refusal is an error answer of the fake server.
type refusal struct {
	status  int
	code    apigen.ErrorCode
	details map[string]any
}

func (r *refusal) body() apigen.ErrorResponse {
	return apitest.Error(r.code, string(r.code), r.details)
}

// newFakeServer installs a fake server behind ts's stub.
func newFakeServer(ts *testServer, now func() time.Time) *fakeServer {
	fs := &fakeServer{
		projects: map[string]*fakeProject{},
		pageSize: 100,
		user:     apigen.UserRef{ID: "5f1c0f8e-7a43-4b55-9a51-1d3c1b2b0a02", Username: "bob"},
		now:      now,
		calls:    map[string]int{},
	}
	fs.install(ts.stub)
	return fs
}

// count is how many times the operation ran.
func (fs *fakeServer) count(op string) int {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.calls[op]
}

// setPageSize changes the page size.
func (fs *fakeServer) setPageSize(n int) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.pageSize = n
}

// setRefuse sets refuse, nil to answer every request again.
func (fs *fakeServer) setRefuse(f func(op, projectID string, cursor *string) *refusal) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.refuse = f
}

// setTamper sets tamper, nil to stop.
func (fs *fakeServer) setTamper(f func(v *apigen.VersionWithFiles)) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.tamper = f
}

// addProject creates an empty project, which the server never holds: a
// first push creates a project with its first version. Tests use it to
// build a line with commit or accept.
func (fs *fakeServer) addProject(name string) string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	id := uuid.NewString()
	fs.projects[id] = &fakeProject{id: id, name: name, tags: map[string]apigen.Tag{}, pubs: map[publicationKey]apigen.Publication{}}
	return id
}

// deleteProject deletes a project, as DELETE /projects/{id} does.
func (fs *fakeServer) deleteProject(id string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	delete(fs.projects, id)
}

// deny makes the user unable (true) or able (false) to view the project.
func (fs *fakeServer) deny(id string, denied bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.projects[id].denied = denied
}

// viewOnly makes the user a viewer of the project (true): reads are
// answered and writes refused with 403 forbidden, as the real server
// refuses a caller without Can edit. False gives the user edit again.
func (fs *fakeServer) viewOnly(id string, viewer bool) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.projects[id].viewer = viewer
}

// line returns the IDs of the project's line, the first first.
func (fs *fakeServer) line(id string) []string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	var out []string
	for _, v := range fs.projects[id].line {
		out = append(out, v.ID)
	}
	return out
}

// replaceLine gives the project a new line of the given versions, as no
// server that keeps the spec does: a line only grows. It stands for a
// server whose line no longer continues what a client copied.
func (fs *fakeServer) replaceLine(id string, line []fakeVersion) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.projects[id].line = line
}

// newFakeVersion builds a version on base with its IDs computed as
// artifact.VersionID and contenthash.Hash compute them.
func newFakeVersion(base *string, manifest, lock, author, description string, createdAt time.Time) fakeVersion {
	createdAt = createdAt.UTC().Truncate(time.Microsecond)
	return fakeVersion{
		Version: apigen.Version{
			ID:            artifact.VersionID(artifact.VersionInputs{Base: base, Manifest: manifest, Lock: lock, Author: author, CreatedAt: createdAt}),
			BaseVersionID: base,
			ContentHash:   contenthash.Hash(manifest, lock),
			Author:        author,
			Description:   description,
			CreatedAt:     createdAt,
		},
		manifest: manifest,
		lock:     lock,
	}
}

// commit pushes a new version with manifest onto the project's latest, as
// a teammate's push does, and returns it.
func (fs *fakeServer) commit(id, manifest, description string) fakeVersion {
	fs.mu.Lock()
	p := fs.projects[id]
	var base *string
	if n := len(p.line); n > 0 {
		latest := p.line[n-1].ID
		base = &latest
	}
	at := fs.now().Add(time.Duration(len(p.line)) * time.Millisecond)
	fs.mu.Unlock()
	v := newFakeVersion(base, manifest, fakeLockFor(manifest), "bob", description, at)
	if r := fs.accept(id, v); r != nil {
		panic(fmt.Sprintf("commit: %+v", *r))
	}
	return v
}

// maxMissing is the most versions the details of a not_latest list.
const maxMissing = 100

// fakeMaxPublicationsPerPush is the most publication records one push or
// first push carries: the spec's maxItems of a pushed version's
// publications, core.MaxPublicationsPerPush on the real server.
const fakeMaxPublicationsPerPush = 100

// accept pushes v onto the project's line by the line rule, as
// pushVersion does after its checks of the body. It returns the refusal,
// or nil when v is in the line now.
func (fs *fakeServer) accept(id string, v fakeVersion) *refusal {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	p, r := fs.project(id)
	if r != nil {
		return r
	}
	for _, have := range p.line {
		if have.ID == v.ID {
			return nil
		}
	}
	var latest *string
	if n := len(p.line); n > 0 {
		latest = &p.line[n-1].ID
	}
	if !sameID(v.BaseVersionID, latest) {
		details := apigen.NotLatestDetails{Missing: []apigen.Version{}}
		if latest != nil {
			details.LatestVersionID = *latest
		}
		// missing is the versions after the pushed version's base, at
		// most maxMissing of them, the first first; missing_count counts
		// them all, and base_in_line says whether the base is in the line
		// (when it is not, missing is the whole line).
		from, baseInLine := 0, v.BaseVersionID == nil
		if v.BaseVersionID != nil {
			for i, have := range p.line {
				if have.ID == *v.BaseVersionID {
					from, baseInLine = i+1, true
				}
			}
		}
		for _, have := range p.line[from:] {
			if len(details.Missing) == maxMissing {
				break
			}
			details.Missing = append(details.Missing, have.Version)
		}
		return &refusal{status: http.StatusConflict, code: apigen.ErrorCodeNotLatest,
			details: map[string]any{"latest_version_id": details.LatestVersionID, "missing": details.Missing,
				"missing_count": len(p.line) - from, "base_in_line": baseInLine}}
	}
	v.PushedBy, v.PushedAt = fs.user, fs.now().UTC()
	p.line = append(p.line, v)
	return nil
}

// setTag puts the tag on versionID, or removes it with versionID "", with
// no comparison, as a teammate's write with overwrite does.
func (fs *fakeServer) setTag(id, name, versionID string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	p := fs.projects[id]
	if versionID == "" {
		delete(p.tags, name)
		return
	}
	p.tags[name] = apigen.Tag{Name: name, VersionID: versionID, UpdatedBy: fs.user, UpdatedAt: fs.now().UTC()}
}

// setPublication records a publication record, as setPublication does.
func (fs *fakeServer) setPublication(id string, ref apigen.PublicationReference, versionID string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	p := fs.projects[id]
	p.pubs[publicationKey{ref.Host, ref.Repository, ref.Tag}] = apigen.Publication{
		Host: ref.Host, Repository: ref.Repository, Tag: ref.Tag, Digest: ref.Digest,
		VersionID: versionID, ReportedBy: fs.user, ReportedAt: fs.now().UTC(),
	}
}

// deletePublication removes the record of a reference.
func (fs *fakeServer) deletePublication(id, host, repository, tag string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	delete(fs.projects[id].pubs, publicationKey{host, repository, tag})
}

// project returns the project, or not_found or forbidden. fs.mu is held.
func (fs *fakeServer) project(id string) (*fakeProject, *refusal) {
	p, ok := fs.projects[id]
	if !ok {
		return nil, &refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound}
	}
	if p.denied {
		return nil, &refusal{status: http.StatusForbidden, code: apigen.ErrorCodeForbidden}
	}
	return p, nil
}

// editable returns the project for a write, or not_found, or forbidden
// when the user cannot view it or is only a viewer. fs.mu is held.
func (fs *fakeServer) editable(id string) (*fakeProject, *refusal) {
	p, r := fs.project(id)
	if r != nil {
		return nil, r
	}
	if p.viewer {
		return nil, &refusal{status: http.StatusForbidden, code: apigen.ErrorCodeForbidden}
	}
	return p, nil
}

// begin counts the operation and runs refuse. fs.mu is held.
func (fs *fakeServer) begin(op, id string, cursor *string) *refusal {
	fs.calls[op]++
	if fs.refuse != nil {
		return fs.refuse(op, id, cursor)
	}
	return nil
}

// checkLimit refuses a limit below 1 or above 500, as the spec's Limit
// parameter does.
func checkLimit(asked *int) *refusal {
	if asked != nil && (*asked < 1 || *asked > 500) {
		return invalidParameter("limit", fmt.Sprint(*asked))
	}
	return nil
}

// limit is the size of a page for the client's limit.
func (fs *fakeServer) limit(asked *int) int {
	n := 100
	if asked != nil {
		n = *asked
	}
	if fs.pageSize < n {
		n = fs.pageSize
	}
	return n
}

func invalidParameter(name, value string) *refusal {
	return &refusal{status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidParameter,
		details: map[string]any{"parameter": name, "value": value}}
}

// invalidBody is the refusal of a body that is not the JSON the route
// takes, naming the field that is wrong, as the server's details.field
// does.
func invalidBody(field string) *refusal {
	return &refusal{status: http.StatusBadRequest, code: apigen.ErrorCodeInvalidBody, details: map[string]any{"field": field}}
}

// fakeVersionID is the spec's pattern of a version ID.
var fakeVersionID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// scopedPage is page for a list whose cursors are issued for scope (the
// project, and the after of a version list): a cursor is scope, a newline
// and the key, and a cursor of another scope is an invalid_parameter, as
// the real server refuses a cursor not issued for the list.
func scopedPage(scope string, keys []string, cursor *string, n int) (from, to int, next string, r *refusal) {
	var key *string
	if cursor != nil {
		k, ok := strings.CutPrefix(*cursor, scope+"\n")
		if !ok {
			return 0, 0, "", invalidParameter("cursor", *cursor)
		}
		key = &k
	}
	from, to, next, r = page(keys, key, n)
	if r != nil {
		if cursor != nil {
			r = invalidParameter("cursor", *cursor)
		}
		return 0, 0, "", r
	}
	if next != "" {
		next = scope + "\n" + next
	}
	return from, to, next, nil
}

// page returns the keys of one page: those after cursor (all with no
// cursor), at most n. keys are in the order of the list. next is the
// cursor of the next page, "" on the last. A cursor that is not a key is
// an invalid_parameter.
func page(keys []string, cursor *string, n int) (from, to int, next string, r *refusal) {
	if cursor != nil {
		from = -1
		for i, k := range keys {
			if k == *cursor {
				from = i + 1
			}
		}
		if from < 0 {
			return 0, 0, "", invalidParameter("cursor", *cursor)
		}
	}
	to = from + n
	if to >= len(keys) {
		return from, len(keys), "", nil
	}
	return from, to, keys[to-1], nil
}

func (fs *fakeServer) listVersions(_ context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.ListVersionsResponseObject, error) {
		return apigen.ListVersionsdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("listVersions", req.ID, req.Params.Cursor); r != nil {
		return refused(r)
	}
	if r := checkLimit(req.Params.Limit); r != nil {
		return refused(r)
	}
	p, r := fs.project(req.ID)
	if r != nil {
		return refused(r)
	}
	start := 0
	scope := req.ID + " -"
	if a := req.Params.After; a != nil {
		if !fakeVersionID.MatchString(*a) {
			return refused(invalidParameter("after", *a))
		}
		scope = req.ID + " " + *a
		start = -1
		for i, v := range p.line {
			if v.ID == *a {
				start = i + 1
			}
		}
		if start < 0 {
			// An after that is not in the line is a 404 that names the
			// version; a 404 with no details is the project.
			return refused(&refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": *a}})
		}
	}
	sel := p.line[start:]
	keys := make([]string, len(sel))
	for i, v := range sel {
		keys[i] = v.ID
	}
	from, to, next, r := scopedPage(scope, keys, req.Params.Cursor, fs.limit(req.Params.Limit))
	if r != nil {
		return refused(r)
	}
	out := apigen.ListVersions200JSONResponse{Versions: []apigen.Version{}, NextCursor: next}
	for _, v := range sel[from:to] {
		out.Versions = append(out.Versions, v.Version)
	}
	return out, nil
}

func (fs *fakeServer) getVersion(_ context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.GetVersionResponseObject, error) {
		return apigen.GetVersiondefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("getVersion", req.ID, nil); r != nil {
		return refused(r)
	}
	p, r := fs.project(req.ID)
	if r != nil {
		return refused(r)
	}
	for _, v := range p.line {
		if v.ID == req.Version {
			out := apigen.VersionWithFiles{
				ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
				Description: v.Description, CreatedAt: v.CreatedAt, PushedBy: v.PushedBy, PushedAt: v.PushedAt,
				Manifest: v.manifest, Lock: v.lock,
			}
			if fs.tamper != nil {
				fs.tamper(&out)
			}
			return apigen.GetVersion200JSONResponse(out), nil
		}
	}
	return refused(&refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": req.Version}})
}

// checkPush checks a pushed version's body as pushVersion does, before the
// line rule.
func (fs *fakeServer) checkPush(body apigen.PushVersionRequest) (fakeVersion, *refusal) {
	if len(body.Publications) > fakeMaxPublicationsPerPush {
		// The spec's maxItems, which the real server checks before any
		// other rule of the body.
		return fakeVersion{}, invalidBody("publications")
	}
	if r := checkReferences(body.Publications); r != nil {
		return fakeVersion{}, r
	}
	if _, err := artifact.ParseManifest(body.Manifest); err != nil || strings.TrimSpace(body.Lock) == "" {
		return fakeVersion{}, &refusal{status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidVersion}
	}
	v := newFakeVersion(body.BaseVersionID, body.Manifest, body.Lock, body.Author, body.Description, body.CreatedAt)
	if v.ID != body.ID || v.ContentHash != body.ContentHash {
		return fakeVersion{}, &refusal{status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeVersionIDMismatch}
	}
	if now := fs.now().UTC(); body.CreatedAt.After(now.Add(5 * time.Minute)) {
		return fakeVersion{}, &refusal{status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidCreationTime,
			details: map[string]any{"server_time": now}}
	}
	return v, nil
}

// storedVersion returns the version of the line, after a push.
func (p *fakeProject) storedVersion(id string) apigen.Version {
	for _, v := range p.line {
		if v.ID == id {
			return v.Version
		}
	}
	return apigen.Version{}
}

// recordPublications stores the records a push carries. fs.mu is held.
func (fs *fakeServer) recordPublications(p *fakeProject, versionID string, refs []apigen.PublicationReference) {
	for _, ref := range refs {
		p.pubs[publicationKey{ref.Host, ref.Repository, ref.Tag}] = apigen.Publication{
			Host: ref.Host, Repository: ref.Repository, Tag: ref.Tag, Digest: ref.Digest,
			VersionID: versionID, ReportedBy: fs.user, ReportedAt: fs.now().UTC(),
		}
	}
}

func (fs *fakeServer) pushVersion(_ context.Context, req apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error) {
	refused := func(r *refusal) (apigen.PushVersionResponseObject, error) {
		return apigen.PushVersiondefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	fs.mu.Lock()
	r := fs.begin("pushVersion", req.ID, nil)
	var p *fakeProject
	if r == nil {
		p, r = fs.editable(req.ID)
	}
	var already bool
	if r == nil {
		for _, have := range p.line {
			already = already || have.ID == req.Body.ID
		}
	}
	fs.mu.Unlock()
	if r != nil {
		return refused(r)
	}
	v, r := fs.checkPush(*req.Body)
	if r != nil {
		return refused(r)
	}
	if r := fs.accept(req.ID, v); r != nil {
		return refused(r)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if already {
		return apigen.PushVersion200JSONResponse(p.storedVersion(v.ID)), nil
	}
	fs.recordPublications(p, v.ID, req.Body.Publications)
	return apigen.PushVersion201JSONResponse(p.storedVersion(v.ID)), nil
}

// checkReferences refuses a publication reference with an empty part, as
// the spec's minLength does: the body is then not a valid request.
func checkReferences(refs []apigen.PublicationReference) *refusal {
	for i, ref := range refs {
		if field := emptyReferencePart(ref.Host, ref.Repository, ref.Tag, ref.Digest); field != "" {
			return invalidBody(fmt.Sprintf("publications[%d].%s", i, field))
		}
	}
	return nil
}

// emptyReferencePart names the first empty part of a reference, or "".
func emptyReferencePart(host, repository, tag, digest string) string {
	for _, f := range []struct{ name, value string }{{"host", host}, {"repository", repository}, {"tag", tag}, {"digest", digest}} {
		if f.value == "" {
			return f.name
		}
	}
	return ""
}

// projectOf is a project as the API returns it.
func (fs *fakeServer) projectOf(p *fakeProject) apigen.Project {
	latest := p.line[len(p.line)-1]
	return apigen.Project{
		ID: p.id, Name: p.name, Owners: []apigen.Subject{userOwner(fs.user)}, Role: apigen.RoleOwner,
		LatestVersion: apigen.VersionRef{ID: latest.ID, Description: latest.Description, PushedBy: latest.PushedBy, PushedAt: latest.PushedAt},
		VersionCount:  len(p.line), CreatedAt: p.line[0].PushedAt,
	}
}

func (fs *fakeServer) createProject(_ context.Context, req apigen.CreateProjectRequestObject) (apigen.CreateProjectResponseObject, error) {
	refused := func(r *refusal) (apigen.CreateProjectResponseObject, error) {
		return apigen.CreateProjectdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	fs.mu.Lock()
	r := fs.begin("createProject", "", nil)
	fs.mu.Unlock()
	if r != nil {
		return refused(r)
	}
	if err := artifact.CheckProjectName(req.Body.Name); err != nil {
		return refused(&refusal{status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidName})
	}
	if req.Body.Version.BaseVersionID != nil {
		return refused(&refusal{status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidVersion})
	}
	v, r := fs.checkPush(req.Body.Version)
	if r != nil {
		return refused(r)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	for _, p := range fs.projects {
		if p.name != req.Body.Name {
			continue
		}
		if !p.denied && len(p.line) > 0 && p.line[0].ID == v.ID {
			return apigen.CreateProject200JSONResponse(fs.projectOf(p)), nil
		}
		return refused(&refusal{status: http.StatusConflict, code: apigen.ErrorCodeNameTaken})
	}
	v.PushedBy, v.PushedAt = fs.user, fs.now().UTC()
	p := &fakeProject{id: uuid.NewString(), name: req.Body.Name, line: []fakeVersion{v},
		tags: map[string]apigen.Tag{}, pubs: map[publicationKey]apigen.Publication{}}
	fs.projects[p.id] = p
	fs.recordPublications(p, v.ID, req.Body.Version.Publications)
	return apigen.CreateProject201JSONResponse(fs.projectOf(p)), nil
}

func (fs *fakeServer) listTags(_ context.Context, req apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.ListTagsResponseObject, error) {
		return apigen.ListTagsdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("listTags", req.ID, req.Params.Cursor); r != nil {
		return refused(r)
	}
	if r := checkLimit(req.Params.Limit); r != nil {
		return refused(r)
	}
	p, r := fs.project(req.ID)
	if r != nil {
		return refused(r)
	}
	keys := make([]string, 0, len(p.tags))
	for name := range p.tags {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	from, to, next, r := scopedPage(req.ID, keys, req.Params.Cursor, fs.limit(req.Params.Limit))
	if r != nil {
		return refused(r)
	}
	out := apigen.ListTags200JSONResponse{Tags: []apigen.Tag{}, NextCursor: next}
	for _, name := range keys[from:to] {
		out.Tags = append(out.Tags, p.tags[name])
	}
	return out, nil
}

// tagConflict is the refusal of a tag write whose expected version is not
// where the tag is.
func tagConflict(t *apigen.Tag) *refusal {
	details := map[string]any{}
	if t != nil {
		details["tag"] = *t
	}
	return &refusal{status: http.StatusConflict, code: apigen.ErrorCodeTagConflict, details: details}
}

func (fs *fakeServer) setTagOp(_ context.Context, req apigen.SetTagRequestObject) (apigen.SetTagResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.SetTagResponseObject, error) {
		return apigen.SetTagdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("setTag", req.ID, nil); r != nil {
		return refused(r)
	}
	if err := artifact.CheckTagName(req.Tag); err != nil {
		return refused(invalidParameter("tag", req.Tag))
	}
	if !fakeVersionID.MatchString(req.Body.VersionID) {
		return refused(invalidBody("version_id"))
	}
	if e := req.Body.ExpectedVersionID; e != nil && !fakeVersionID.MatchString(*e) {
		return refused(invalidBody("expected_version_id"))
	}
	p, r := fs.editable(req.ID)
	if r != nil {
		return refused(r)
	}
	if p.storedVersion(req.Body.VersionID).ID == "" {
		return refused(&refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": req.Body.VersionID}})
	}
	cur, has := p.tags[req.Tag]
	if has && cur.VersionID == req.Body.VersionID {
		// A write that changes nothing: the tag as it was, with the version
		// it is on as the previous one, as the server answers it.
		prev := cur.VersionID
		return apigen.SetTag200JSONResponse{Name: cur.Name, VersionID: cur.VersionID, UpdatedBy: cur.UpdatedBy, UpdatedAt: cur.UpdatedAt, PreviousVersionID: &prev}, nil
	}
	if !req.Body.Overwrite {
		var where *string
		if has {
			where = &cur.VersionID
		}
		if !sameID(where, req.Body.ExpectedVersionID) {
			if has {
				return refused(tagConflict(&cur))
			}
			return refused(tagConflict(nil))
		}
	}
	next := apigen.Tag{Name: req.Tag, VersionID: req.Body.VersionID, UpdatedBy: fs.user, UpdatedAt: fs.now().UTC()}
	p.tags[req.Tag] = next
	out := apigen.SetTag200JSONResponse{Name: next.Name, VersionID: next.VersionID, UpdatedBy: next.UpdatedBy, UpdatedAt: next.UpdatedAt, Changed: true}
	if has {
		prev := cur.VersionID
		out.PreviousVersionID = &prev
	}
	return out, nil
}

func (fs *fakeServer) deleteTagOp(_ context.Context, req apigen.DeleteTagRequestObject) (apigen.DeleteTagResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.DeleteTagResponseObject, error) {
		return apigen.DeleteTagdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("deleteTag", req.ID, nil); r != nil {
		return refused(r)
	}
	if err := artifact.CheckTagName(req.Tag); err != nil {
		return refused(invalidParameter("tag", req.Tag))
	}
	if e := req.Params.ExpectedVersionID; e != nil && !fakeVersionID.MatchString(*e) {
		return refused(invalidParameter("expected_version_id", *e))
	}
	p, r := fs.editable(req.ID)
	if r != nil {
		return refused(r)
	}
	cur, has := p.tags[req.Tag]
	if !has {
		return apigen.DeleteTag204Response{}, nil
	}
	overwrite := req.Params.Overwrite != nil && *req.Params.Overwrite
	if !overwrite && !sameID(&cur.VersionID, req.Params.ExpectedVersionID) {
		return refused(tagConflict(&cur))
	}
	delete(p.tags, req.Tag)
	return apigen.DeleteTag204Response{}, nil
}

func pubCursor(k publicationKey) string { return k.host + "\n" + k.repository + "\n" + k.tag }

func (fs *fakeServer) listPublications(_ context.Context, req apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.ListPublicationsResponseObject, error) {
		return apigen.ListPublicationsdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("listPublications", req.ID, req.Params.Cursor); r != nil {
		return refused(r)
	}
	if r := checkLimit(req.Params.Limit); r != nil {
		return refused(r)
	}
	p, r := fs.project(req.ID)
	if r != nil {
		return refused(r)
	}
	byCursor := make(map[string]apigen.Publication, len(p.pubs))
	keys := make([]string, 0, len(p.pubs))
	for k, pub := range p.pubs {
		c := pubCursor(k)
		byCursor[c] = pub
		keys = append(keys, c)
	}
	sort.Strings(keys)
	from, to, next, r := scopedPage(req.ID, keys, req.Params.Cursor, fs.limit(req.Params.Limit))
	if r != nil {
		return refused(r)
	}
	out := apigen.ListPublications200JSONResponse{Publications: []apigen.Publication{}, NextCursor: next}
	for _, k := range keys[from:to] {
		out.Publications = append(out.Publications, byCursor[k])
	}
	return out, nil
}

func (fs *fakeServer) setPublicationOp(_ context.Context, req apigen.SetPublicationRequestObject) (apigen.SetPublicationResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	refused := func(r *refusal) (apigen.SetPublicationResponseObject, error) {
		return apigen.SetPublicationdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("setPublication", req.ID, nil); r != nil {
		return refused(r)
	}
	b := req.Body
	if field := emptyReferencePart(b.Host, b.Repository, b.Tag, b.Digest); field != "" {
		return refused(invalidBody(field))
	}
	if !fakeVersionID.MatchString(b.VersionID) {
		return refused(invalidBody("version_id"))
	}
	p, r := fs.editable(req.ID)
	if r != nil {
		return refused(r)
	}
	if p.storedVersion(b.VersionID).ID == "" {
		return refused(&refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": b.VersionID}})
	}
	key := publicationKey{b.Host, b.Repository, b.Tag}
	if cur, ok := p.pubs[key]; ok && cur.VersionID == b.VersionID && cur.Digest == b.Digest {
		return apigen.SetPublication200JSONResponse(cur), nil
	}
	pub := apigen.Publication{Host: b.Host, Repository: b.Repository, Tag: b.Tag, Digest: b.Digest,
		VersionID: b.VersionID, ReportedBy: fs.user, ReportedAt: fs.now().UTC()}
	p.pubs[key] = pub
	return apigen.SetPublication200JSONResponse(pub), nil
}

func (fs *fakeServer) deletePublicationOp(_ context.Context, req apigen.DeletePublicationRequestObject) (apigen.DeletePublicationResponseObject, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if r := fs.begin("deletePublication", req.ID, nil); r != nil {
		return apigen.DeletePublicationdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	for _, q := range []struct{ name, value string }{{"host", req.Params.Host}, {"repository", req.Params.Repository}, {"tag", req.Params.Tag}} {
		if q.value == "" {
			r := invalidParameter(q.name, q.value)
			return apigen.DeletePublicationdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
		}
	}
	p, r := fs.editable(req.ID)
	if r != nil {
		return apigen.DeletePublicationdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	delete(p.pubs, publicationKey{req.Params.Host, req.Params.Repository, req.Params.Tag})
	return apigen.DeletePublication204Response{}, nil
}

// install sets the ten operations of the stub.
func (fs *fakeServer) install(stub *apitest.Stub) {
	stub.ListVersionsFunc = fs.listVersions
	stub.GetVersionFunc = fs.getVersion
	stub.PushVersionFunc = fs.pushVersion
	stub.CreateProjectFunc = fs.createProject
	stub.ListTagsFunc = fs.listTags
	stub.SetTagFunc = fs.setTagOp
	stub.DeleteTagFunc = fs.deleteTagOp
	stub.ListPublicationsFunc = fs.listPublications
	stub.SetPublicationFunc = fs.setPublicationOp
	stub.DeletePublicationFunc = fs.deletePublicationOp
}
