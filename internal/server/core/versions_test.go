package core_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// clockAt is the time of the clock the version tests run with: after
// every coretest.VersionTime a test uses.
var clockAt = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

// lineFixture is a project with a line, its owner, and a user of each
// other role.
type lineFixture struct {
	svc     *core.Service
	db      *gorm.DB
	clock   *coretest.Clock
	project core.Project
	line    []core.VersionSummary
	owner   core.Caller
	editor  core.Caller
	viewer  core.Caller
	admin   core.Caller
	none    core.Caller
	// groupEditor can edit through a group.
	groupEditor core.Caller
}

// newLine creates a project named demo with a line of n versions, pushed
// by its owner, and gives the other users their roles.
func newLine(t *testing.T, d coretest.Database, n int) *lineFixture {
	t.Helper()
	f := &lineFixture{clock: coretest.NewClock(clockAt)}
	f.svc, f.db = d.Service(t, core.Options{Now: f.clock.Now})
	f.owner = core.Caller{User: coretest.AddUser(t, f.db, "owner")}
	f.editor = core.Caller{User: coretest.AddUser(t, f.db, "editor")}
	f.viewer = core.Caller{User: coretest.AddUser(t, f.db, "viewer")}
	f.admin = core.Caller{User: coretest.AddUser(t, f.db, "root"), Admin: true}
	f.none = core.Caller{User: coretest.AddUser(t, f.db, "stranger")}
	f.groupEditor = core.Caller{User: coretest.AddUser(t, f.db, "member")}
	f.project, f.line = coretest.PushLine(t, f.svc, f.owner, "demo", n)
	coretest.AddUserShare(t, f.db, f.project, f.editor.User, core.RoleEdit)
	coretest.AddUserShare(t, f.db, f.project, f.viewer.User, core.RoleView)
	g := coretest.AddGroup(t, f.db, "data", f.groupEditor.User)
	coretest.AddGroupShare(t, f.db, f.project, g, core.RoleEdit)
	return f
}

func (f *lineFixture) latest() string { return f.line[len(f.line)-1].ID }

// next is a valid version on the line's latest version.
func (f *lineFixture) next(i int) core.PushedVersion {
	return coretest.VersionOn(coretest.Ptr(f.latest()), 1000+i)
}

func (f *lineFixture) projectRow(t *testing.T) core.Project {
	t.Helper()
	var p core.Project
	if err := f.db.Take(&p, "id = ?", f.project.ID).Error; err != nil {
		t.Fatal(err)
	}
	return p
}

// listAll reads a project's whole line, page by page.
func listAll(t *testing.T, svc *core.Service, caller core.Caller, projectID uuid.UUID, after string, limit int) []core.VersionSummary {
	t.Helper()
	var out []core.VersionSummary
	cursor := ""
	for {
		pg, err := svc.ListVersions(context.Background(), caller, projectID, core.ListVersionsRequest{
			After: after, Page: core.PageRequest{Limit: &limit, Cursor: cursor},
		})
		if err != nil {
			t.Fatalf("ListVersions: %v", err)
		}
		if len(pg.Items) > limit {
			t.Fatalf("a page of %d with a limit of %d", len(pg.Items), limit)
		}
		out = append(out, pg.Items...)
		if pg.NextCursor == "" {
			return out
		}
		cursor = pg.NextCursor
	}
}

// sameVersion compares two versions by value, the base included.
func sameVersion(a, b core.VersionSummary) bool {
	return a.ID == b.ID && sameID(a.BaseVersionID, b.BaseVersionID) && a.ContentHash == b.ContentHash &&
		a.Author == b.Author && a.Description == b.Description && a.CreatedAt.Equal(b.CreatedAt) &&
		a.PushedBy == b.PushedBy && a.PushedAt.Equal(b.PushedAt)
}

func sameVersions(a, b []core.VersionSummary) bool {
	return slices.EqualFunc(a, b, sameVersion)
}

// sameID compares two optional version IDs.
func sameID(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func ids(vs []core.VersionSummary) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.ID
	}
	return out
}

// checkChain fails unless vs is one chain: the first has no base, and
// every other is based on the one before.
func checkChain(t *testing.T, vs []core.VersionSummary) {
	t.Helper()
	for i, v := range vs {
		switch {
		case i == 0 && v.BaseVersionID != nil:
			t.Errorf("the first version %s has the base %s", v.ID, *v.BaseVersionID)
		case i > 0 && (v.BaseVersionID == nil || *v.BaseVersionID != vs[i-1].ID):
			t.Errorf("version %d, %s, is not based on %s", i, v.ID, vs[i-1].ID)
		}
	}
}

// TestCreateProject checks the first push: the project, the caller's
// Owner share, the first version as sent, the latest version, the answer
// and the entries project.create and version.push, in one transaction.
func TestCreateProject(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(clockAt)
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		v := coretest.NewVersion(nil, coretest.Manifest("demo", 1), coretest.Lock(1), "Ada <ada@example.com>",
			time.Date(2029, 12, 31, 23, 0, 0, 123456789, time.FixedZone("x", 3600)))
		v.Description = "first"

		got, err := svc.CreateProject(context.Background(), ada, core.CreateProjectRequest{Name: "demo", Version: v})
		if err != nil {
			t.Fatal(err)
		}
		p := got.Project
		if p.Name != "demo" || p.CreatedBy != ada.User.ID || p.LatestVersionID == nil || *p.LatestVersionID != v.ID {
			t.Errorf("project %+v", p)
		}
		if got.Role != core.RoleOwner || !slices.Equal(got.Owners, []core.Subject{{Kind: core.SubjectUser, ID: ada.User.ID, Name: "ada"}}) || len(got.Publications) != 0 {
			t.Errorf("answer %+v", got)
		}
		wantCreated := time.Date(2029, 12, 31, 22, 0, 0, 123456000, time.UTC)
		want := core.VersionSummary{
			ID: v.ID, ContentHash: v.ContentHash, Author: "Ada <ada@example.com>", Description: "first",
			CreatedAt: wantCreated, PushedBy: ada.User.Ref(), PushedAt: clockAt,
		}
		if !sameVersion(got.Version, want) {
			t.Errorf("version\n got %+v\nwant %+v", got.Version, want)
		}

		var row core.Project
		if err := db.Take(&row, "id = ?", p.ID).Error; err != nil || row.LatestVersionID == nil || *row.LatestVersionID != v.ID {
			t.Errorf("project row %+v, %v", row, err)
		}
		owners, err := core.ProjectOwners(svc, []uuid.UUID{p.ID})
		if err != nil || !slices.Equal(owners[p.ID], []core.Subject{{Kind: core.SubjectUser, ID: ada.User.ID, Name: "ada"}}) {
			t.Errorf("owners %v, %v", owners, err)
		}
		if _, role, err := svc.Authorize(context.Background(), ada, p.ID, core.RoleOwner); err != nil || role != core.RoleOwner {
			t.Errorf("the pusher is not an owner: %s, %v", role, err)
		}
		full, err := svc.GetVersion(context.Background(), ada, p.ID, v.ID)
		if err != nil || !sameVersion(full.VersionSummary, want) || full.Manifest != v.Manifest || full.Lock != v.Lock {
			t.Errorf("stored version %+v, %v", full, err)
		}

		es := entries(t, db)
		if got := actions(es); !slices.Equal(got, []string{"project.create demo", "version.push demo"}) {
			t.Fatalf("entries %v", got)
		}
		for _, e := range es {
			if e.ActorID != ada.User.ID || e.TargetKind != core.TargetProject || e.TargetID != p.ID.String() {
				t.Errorf("entry %+v", e)
			}
		}
		if d := detailsOf(t, es[0]); d["name"] != "demo" || d["owner_id"] != ada.User.ID.String() || d["owner_username"] != "ada" {
			t.Errorf("project.create details %v", d)
		}
		pushDetails := detailsOf(t, es[1])
		if pushDetails["version_id"] != v.ID || pushDetails["base_version_id"] != nil {
			t.Errorf("version.push details %v", pushDetails)
		}
		if l := pushDetails["latest_version_id"].(map[string]any); l["old"] != nil || l["new"] != v.ID {
			t.Errorf("version.push latest %v", l)
		}
		for _, e := range es {
			if strings.Contains(e.Details, "workspace") || strings.Contains(e.Details, "version: 6") {
				t.Errorf("an entry holds a file: %s", e.Details)
			}
		}
	})
}

// TestCreateProjectRefusals checks the refusals of a first push, and that
// none of them writes anything.
func TestCreateProjectRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(clockAt)
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		bob := core.Caller{User: coretest.AddUser(t, db, "bob")}
		root := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
		taken, _ := coretest.PushLine(t, svc, bob, "taken", 1)
		before := len(entries(t, db))

		good := coretest.VersionOn(nil, 1)
		wrongID := good
		wrongID.ID = strings.Repeat("0", 64)
		withBase := coretest.VersionOn(coretest.Ptr(strings.Repeat("a", 64)), 1)
		ahead := coretest.NewVersion(nil, coretest.Manifest("demo", 1), coretest.Lock(1), "ada", clockAt.Add(core.MaxCreationTimeAhead+time.Microsecond))
		badManifest := coretest.NewVersion(nil, "not toml [", coretest.Lock(1), "ada", coretest.VersionTime(1))
		badPub := coretest.VersionOn(nil, 1)
		badPub.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "x"}, Digest: "sha256:1"}}

		for _, c := range []struct {
			name   string
			caller core.Caller
			req    core.CreateProjectRequest
			want   error
		}{
			{"invalid name", ada, core.CreateProjectRequest{Name: "Demo", Version: good}, core.ErrInvalidName},
			{"empty name", ada, core.CreateProjectRequest{Name: "", Version: good}, core.ErrInvalidName},
			{"a base", ada, core.CreateProjectRequest{Name: "demo", Version: withBase}, core.ErrInvalidVersion},
			{"bad pixi.toml", ada, core.CreateProjectRequest{Name: "demo", Version: badManifest}, core.ErrInvalidVersion},
			{"wrong ID", ada, core.CreateProjectRequest{Name: "demo", Version: wrongID}, core.ErrVersionIDMismatch},
			{"ahead", ada, core.CreateProjectRequest{Name: "demo", Version: ahead}, core.ErrInvalidCreationTime},
			{"a record with no tag", ada, core.CreateProjectRequest{Name: "demo", Version: badPub}, core.ErrInvalidField},
			{"name taken, not visible", ada, core.CreateProjectRequest{Name: "taken", Version: good}, core.ErrNameTaken},
			{"name taken, own", bob, core.CreateProjectRequest{Name: "taken", Version: good}, core.ErrNameTaken},
			{"name taken, admin", root, core.CreateProjectRequest{Name: "taken", Version: good}, core.ErrNameTaken},
		} {
			_, err := svc.CreateProject(context.Background(), c.caller, c.req)
			if !errors.Is(err, c.want) {
				t.Errorf("%s: got %v, want %v", c.name, err, c.want)
				continue
			}
			if errors.Is(err, core.ErrNameTaken) && (strings.Contains(err.Error(), taken.ID.String()) || strings.Contains(err.Error(), "bob")) {
				t.Errorf("%s: name_taken names the project or its owner: %v", c.name, err)
			}
		}
		if _, err := svc.CreateProject(context.Background(), ada, core.CreateProjectRequest{Name: "Demo", Version: good}); !strings.Contains(fmt.Sprint(err), "lowercase") {
			t.Errorf("invalid name does not say the rule: %v", err)
		}
		var fe *core.InvalidFieldError
		if _, err := svc.CreateProject(context.Background(), ada, core.CreateProjectRequest{Name: "demo", Version: badPub}); !errors.As(err, &fe) || fe.Name != "version.publications[0].tag" {
			t.Errorf("a record with no tag: %v", err)
		}
		if n := count(t, db, &core.Project{}); n != 1 {
			t.Errorf("%d projects after refusals", n)
		}
		if n := count(t, db, &core.ProjectVersion{}); n != 1 {
			t.Errorf("%d versions after refusals", n)
		}
		if n := len(entries(t, db)); n != before {
			t.Errorf("refusals wrote %d entries", n-before)
		}
	})
}

// TestCreateProjectSentAgain checks that a first push sent again by a
// caller who can edit the project is accepted again, changes nothing and
// answers the project as it is now, and that anyone else, or another
// first version, still gets name_taken.
func TestCreateProjectSentAgain(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		clock := coretest.NewClock(clockAt)
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		ctx := context.Background()
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		editor := core.Caller{User: coretest.AddUser(t, db, "editor")}
		viewer := core.Caller{User: coretest.AddUser(t, db, "viewer")}
		stranger := core.Caller{User: coretest.AddUser(t, db, "stranger")}
		root := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
		first := coretest.VersionOn(nil, 1)
		first.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "org/demo", Tag: "v1"}, Digest: "sha256:1"}}
		req := core.CreateProjectRequest{Name: "demo", Version: first}
		created, err := svc.CreateProject(ctx, ada, req)
		if err != nil || !created.Created || created.VersionCount != 1 || created.Latest.ID != first.ID {
			t.Fatalf("first push: %+v, %v", created, err)
		}
		clock.Advance(time.Minute)
		second, err := svc.PushVersion(ctx, ada, created.Project.ID, coretest.VersionOn(&first.ID, 2))
		if err != nil {
			t.Fatal(err)
		}
		coretest.AddUserShare(t, db, created.Project, editor.User, core.RoleEdit)
		coretest.AddUserShare(t, db, created.Project, viewer.User, core.RoleView)
		clock.Advance(time.Minute)
		before := len(entries(t, db))

		for _, c := range []struct {
			name   string
			caller core.Caller
			role   core.Role
		}{
			{"the creator", ada, core.RoleOwner},
			{"an editor", editor, core.RoleEdit},
			{"an admin", root, core.RoleOwner},
		} {
			// The records sent again differ: they change nothing either.
			again := req
			again.Version.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "quay.io", Repository: "x", Tag: "y"}, Digest: "sha256:9"}}
			got, err := svc.CreateProject(ctx, c.caller, again)
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
				continue
			}
			if got.Created || got.Project.ID != created.Project.ID || got.Role != c.role || got.VersionCount != 2 ||
				got.Version.ID != first.ID || got.Latest.ID != second.Version.ID || !sameVersion(got.Version, created.Version) ||
				!slices.Equal(got.Owners, []core.Subject{{Kind: core.SubjectUser, ID: ada.User.ID, Name: "ada"}}) || len(got.Publications) != 1 || got.Publications[0].Host != "ghcr.io" {
				t.Errorf("%s: answer %+v", c.name, got)
			}
			if got.Project.LatestVersionID == nil || *got.Project.LatestVersionID != second.Version.ID {
				t.Errorf("%s: the project's latest version %v", c.name, got.Project.LatestVersionID)
			}
		}

		other := coretest.VersionOn(nil, 3)
		for _, c := range []struct {
			name   string
			caller core.Caller
			req    core.CreateProjectRequest
		}{
			{"a viewer", viewer, req},
			{"a stranger", stranger, req},
			{"another first version", ada, core.CreateProjectRequest{Name: "demo", Version: other}},
			{"another first version, by an admin", root, core.CreateProjectRequest{Name: "demo", Version: other}},
		} {
			_, err := svc.CreateProject(ctx, c.caller, c.req)
			if !errors.Is(err, core.ErrNameTaken) {
				t.Errorf("%s: got %v, want name_taken", c.name, err)
				continue
			}
			if strings.Contains(err.Error(), created.Project.ID.String()) || strings.Contains(err.Error(), "ada") {
				t.Errorf("%s: name_taken names the project or its owner: %v", c.name, err)
			}
		}

		if n := len(entries(t, db)); n != before {
			t.Errorf("first pushes sent again wrote %d entries", n-before)
		}
		if p, v, pub := count(t, db, &core.Project{}), count(t, db, &core.ProjectVersion{}), count(t, db, &core.ProjectPublication{}); p != 1 || v != 2 || pub != 1 {
			t.Errorf("%d projects, %d versions, %d records", p, v, pub)
		}
	})
}

// TestCreateProjectSentAgainConcurrent checks that one first push sent
// twice at once creates the project once and answers the other as sent
// again, not name_taken.
func TestCreateProjectSentAgainConcurrent(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{Now: coretest.NewClock(clockAt).Now})
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		const n = 6
		results := make([]*core.CreatedProject, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				results[i], errs[i] = svc.CreateProject(context.Background(), ada, core.CreateProjectRequest{Name: "demo", Version: coretest.VersionOn(nil, 1)})
			})
		}
		wg.Wait()
		created := 0
		for i, err := range errs {
			if err != nil {
				t.Errorf("push %d: %v", i, err)
				continue
			}
			if results[i].Created {
				created++
			}
		}
		if created != 1 {
			t.Errorf("%d pushes created the project", created)
		}
		if got := actions(entries(t, db)); !slices.Equal(got, []string{"project.create demo", "version.push demo"}) {
			t.Errorf("entries %v", got)
		}
	})
}

// TestCreateProjectConcurrent checks that first pushes of one name that
// arrive together create one project: the others get name_taken.
func TestCreateProjectConcurrent(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{Now: coretest.NewClock(clockAt).Now})
		const n = 8
		callers := make([]core.Caller, n)
		for i := range callers {
			callers[i] = core.Caller{User: coretest.AddUser(t, db, fmt.Sprintf("u%d", i))}
		}
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				_, errs[i] = svc.CreateProject(context.Background(), callers[i], core.CreateProjectRequest{Name: "demo", Version: coretest.VersionOn(nil, i)})
			})
		}
		wg.Wait()
		created := 0
		for i, err := range errs {
			switch {
			case err == nil:
				created++
			case !errors.Is(err, core.ErrNameTaken):
				t.Errorf("push %d: %v", i, err)
			}
		}
		if created != 1 {
			t.Errorf("%d first pushes created the project", created)
		}
		if p, v, s := count(t, db, &core.Project{}), count(t, db, &core.ProjectVersion{}), count(t, db, &core.ProjectShare{}); p != 1 || v != 1 || s != 1 {
			t.Errorf("%d projects, %d versions, %d shares", p, v, s)
		}
		if got := actions(entries(t, db)); !slices.Equal(got, []string{"project.create demo", "version.push demo"}) {
			t.Errorf("entries %v", got)
		}
	})
}

// TestPushVersion checks an accepted push: the version as stored, the
// latest version, the answer and its version.push entry.
func TestPushVersion(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		f.clock.Advance(time.Hour)
		v := f.next(1)
		// Exactly five minutes ahead is accepted.
		v = coretest.NewVersion(v.BaseVersionID, v.Manifest, v.Lock, "ed", f.clock.Now().Add(core.MaxCreationTimeAhead))
		res, err := f.svc.PushVersion(context.Background(), f.editor, f.project.ID, v)
		if err != nil {
			t.Fatal(err)
		}
		want := core.VersionSummary{
			ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: "ed", Description: v.Description,
			CreatedAt: v.CreatedAt, PushedBy: f.editor.User.Ref(), PushedAt: clockAt.Add(time.Hour),
		}
		if !res.Created || res.LatestVersionID != v.ID || !sameVersion(res.Version, want) || len(res.Publications) != 0 {
			t.Errorf("answer %+v\nwant version %+v", res, want)
		}
		if p := f.projectRow(t); *p.LatestVersionID != v.ID || !p.UpdatedAt.Equal(clockAt.Add(time.Hour)) {
			t.Errorf("project %+v", p)
		}
		got := listAll(t, f.svc, f.viewer, f.project.ID, "", 10)
		if !slices.Equal(ids(got), []string{f.line[0].ID, f.line[1].ID, v.ID}) || !sameVersion(got[2], want) {
			t.Errorf("line %v", got)
		}
		es := entries(t, f.db)
		last := es[len(es)-1]
		if last.Action != string(core.ActionVersionPush) || last.ActorID != f.editor.User.ID || last.TargetID != f.project.ID.String() || last.TargetName != "demo" {
			t.Fatalf("entry %+v", last)
		}
		dt := detailsOf(t, last)
		l := dt["latest_version_id"].(map[string]any)
		if dt["version_id"] != v.ID || dt["base_version_id"] != f.latest() || l["old"] != f.latest() || l["new"] != v.ID {
			t.Errorf("details %v", dt)
		}
	})
}

// TestPushRefusals checks every refusal of a push, with what it carries,
// and that a refused push writes nothing.
func TestPushRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 3)
		ctx := context.Background()
		before := len(entries(t, f.db))
		base := coretest.Ptr(f.latest())
		good := f.next(1)

		wrongID := good
		wrongID.ID = strings.Repeat("0", 64)
		wrongHash := good
		wrongHash.ContentHash = "sha-000000000000"
		noHash := good
		noHash.ContentHash = ""
		// The description is not part of the ID; the author is.
		otherAuthor := good
		otherAuthor.Author = "mallory"
		emptyBase := good
		emptyBase.BaseVersionID = coretest.Ptr("")
		emptyLock := coretest.NewVersion(base, coretest.Manifest("demo", 9), "", "ada", coretest.VersionTime(9))
		blankLock := coretest.NewVersion(base, coretest.Manifest("demo", 9), " \n\t", "ada", coretest.VersionTime(9))
		noWorkspace := coretest.NewVersion(base, "[dependencies]\npython = \"3.12\"\n", coretest.Lock(9), "ada", coretest.VersionTime(9))
		emptyManifest := coretest.NewVersion(base, "", coretest.Lock(9), "ada", coretest.VersionTime(9))
		ahead := coretest.NewVersion(base, coretest.Manifest("demo", 9), coretest.Lock(9), "ada", clockAt.Add(core.MaxCreationTimeAhead+time.Microsecond))
		onOlder := coretest.VersionOn(coretest.Ptr(f.line[0].ID), 9)
		noBase := coretest.VersionOn(nil, 9)
		unknownBase := coretest.VersionOn(coretest.Ptr(strings.Repeat("b", 64)), 9)
		badPub := good
		badPub.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "x", Tag: "v1"}}}

		for _, c := range []struct {
			name    string
			caller  core.Caller
			project uuid.UUID
			v       core.PushedVersion
			want    error
		}{
			{"no project", f.owner, uuid.New(), good, core.ErrNotFound},
			{"no role", f.none, f.project.ID, good, core.ErrForbidden},
			{"view only", f.viewer, f.project.ID, good, core.ErrForbidden},
			{"wrong ID", f.editor, f.project.ID, wrongID, core.ErrVersionIDMismatch},
			{"wrong content hash", f.editor, f.project.ID, wrongHash, core.ErrVersionIDMismatch},
			{"no content hash", f.editor, f.project.ID, noHash, core.ErrVersionIDMismatch},
			{"another author", f.editor, f.project.ID, otherAuthor, core.ErrVersionIDMismatch},
			{"an empty base", f.editor, f.project.ID, emptyBase, core.ErrVersionIDMismatch},
			{"empty pixi.lock", f.editor, f.project.ID, emptyLock, core.ErrInvalidVersion},
			{"blank pixi.lock", f.editor, f.project.ID, blankLock, core.ErrInvalidVersion},
			{"no workspace", f.editor, f.project.ID, noWorkspace, core.ErrInvalidVersion},
			{"empty pixi.toml", f.editor, f.project.ID, emptyManifest, core.ErrInvalidVersion},
			{"ahead", f.editor, f.project.ID, ahead, core.ErrInvalidCreationTime},
			{"on an older version", f.editor, f.project.ID, onOlder, core.ErrNotLatest},
			{"no base", f.editor, f.project.ID, noBase, core.ErrNotLatest},
			{"an unknown base", f.editor, f.project.ID, unknownBase, core.ErrNotLatest},
			{"a record with no digest", f.editor, f.project.ID, badPub, core.ErrInvalidField},
		} {
			if _, err := f.svc.PushVersion(ctx, c.caller, c.project, c.v); !errors.Is(err, c.want) {
				t.Errorf("%s: got %v, want %v", c.name, err, c.want)
			}
		}

		_, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, ahead)
		var ct *core.CreationTimeError
		if !errors.As(err, &ct) || !ct.ServerTime.Equal(clockAt) || !ct.CreatedAt.Equal(ahead.CreatedAt) {
			t.Errorf("creation time error %+v", err)
		}
		_, err = f.svc.PushVersion(ctx, f.editor, f.project.ID, badPub)
		var fe *core.InvalidFieldError
		if !errors.As(err, &fe) || fe.Name != "publications[0].digest" {
			t.Errorf("record error %v", err)
		}

		if n := count(t, f.db, &core.ProjectVersion{}); n != 3 {
			t.Errorf("%d versions after refusals", n)
		}
		if p := f.projectRow(t); *p.LatestVersionID != f.latest() {
			t.Errorf("the latest version moved to %s", *p.LatestVersionID)
		}
		if n := len(entries(t, f.db)); n != before {
			t.Errorf("refusals wrote %d entries", n-before)
		}
	})
}

// TestPushCheckOrder checks that the checks run in the order of the
// design: a caller who cannot edit learns nothing about the version, and
// each check comes before the next.
func TestPushCheckOrder(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		older := coretest.Ptr(f.line[0].ID)
		bad := coretest.NewVersion(older, "nope", "", "ada", clockAt.Add(time.Hour))
		bad.ID = "x"
		wrongAndAhead := coretest.NewVersion(older, coretest.Manifest("demo", 5), coretest.Lock(5), "ada", clockAt.Add(time.Hour))
		wrongAndAhead.ID = "x"
		aheadAndOld := coretest.NewVersion(older, coretest.Manifest("demo", 5), coretest.Lock(5), "ada", clockAt.Add(time.Hour))

		for _, c := range []struct {
			name    string
			caller  core.Caller
			project uuid.UUID
			v       core.PushedVersion
			want    error
		}{
			{"a missing project first", f.none, uuid.New(), bad, core.ErrNotFound},
			{"no role before anything", f.none, f.project.ID, bad, core.ErrForbidden},
			{"view before anything", f.viewer, f.project.ID, bad, core.ErrForbidden},
			{"the files before the IDs", f.editor, f.project.ID, bad, core.ErrInvalidVersion},
			{"the IDs before the time", f.editor, f.project.ID, wrongAndAhead, core.ErrVersionIDMismatch},
			{"the time before the line rule", f.editor, f.project.ID, aheadAndOld, core.ErrInvalidCreationTime},
		} {
			if _, err := f.svc.PushVersion(ctx, c.caller, c.project, c.v); !errors.Is(err, c.want) {
				t.Errorf("%s: got %v, want %v", c.name, err, c.want)
			}
		}
	})
}

// TestPushRoles checks who can push: Can edit, given to the user or a
// group, Owner and an admin; not Can view and not someone with no role.
func TestPushRoles(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		base := f.latest()
		for i, c := range []struct {
			name   string
			caller core.Caller
			ok     bool
		}{
			{"view", f.viewer, false},
			{"none", f.none, false},
			{"edit", f.editor, true},
			{"group edit", f.groupEditor, true},
			{"owner", f.owner, true},
			{"admin", f.admin, true},
		} {
			res, err := f.svc.PushVersion(ctx, c.caller, f.project.ID, coretest.VersionOn(&base, i+1))
			switch {
			case c.ok && err != nil:
				t.Errorf("%s: %v", c.name, err)
			case !c.ok && !errors.Is(err, core.ErrForbidden):
				t.Errorf("%s: got %v, want ErrForbidden", c.name, err)
			case c.ok:
				base = res.Version.ID
				if res.Version.PushedBy != c.caller.User.Ref() {
					t.Errorf("%s: pushed by %+v", c.name, res.Version.PushedBy)
				}
			}
		}
	})
}

// TestPushRepeated checks that a version already in the line is accepted
// again and changes nothing, also after later versions, and that a
// version on a base that was replaced is still refused.
func TestPushRepeated(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 3)
		ctx := context.Background()
		before := len(entries(t, f.db))
		f.clock.Advance(time.Hour)
		for i, v := range f.line {
			again := coretest.VersionOn(v.BaseVersionID, i)
			again.Description = "another description"
			again.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "h", Repository: "r", Tag: "t"}, Digest: "d"}}
			res, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, again)
			if err != nil {
				t.Fatalf("version %d again: %v", i, err)
			}
			if res.Created || !sameVersion(res.Version, v) || res.LatestVersionID != f.latest() || len(res.Publications) != 0 {
				t.Errorf("version %d again: %+v, want %+v", i, res, v)
			}
		}
		if n := len(entries(t, f.db)); n != before {
			t.Errorf("repeated pushes wrote %d entries", n-before)
		}
		if n := count(t, f.db, &core.ProjectPublication{}); n != 0 {
			t.Errorf("a repeated push stored %d records", n)
		}
		if p := f.projectRow(t); !p.UpdatedAt.Equal(clockAt) {
			t.Errorf("a repeated push changed the project: %+v", p)
		}
		// A repeat is still checked first.
		if _, err := f.svc.PushVersion(ctx, f.viewer, f.project.ID, coretest.VersionOn(nil, 0)); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("repeat by a viewer: %v", err)
		}
	})
}

// TestLineRuleConcurrent checks acceptance criterion One line of
// https://github.com/nebari-dev/nebi/issues/733: of pushes of different
// versions on one base that arrive together exactly one is accepted, the
// others are refused with not_latest naming the accepted one, and the line
// is one chain afterwards. Pushes of one version that arrive together are
// all accepted, and record it once.
func TestLineRuleConcurrent(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		const n = 8
		base := f.latest()
		results := make([]*core.PushResult, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				results[i], errs[i] = f.svc.PushVersion(ctx, f.editor, f.project.ID, coretest.VersionOn(&base, 100+i))
			})
		}
		wg.Wait()
		var winner string
		for i, err := range errs {
			if err == nil {
				if winner != "" {
					t.Fatalf("two pushes on one base were accepted: %s and %s", winner, results[i].Version.ID)
				}
				winner = results[i].Version.ID
			}
		}
		if winner == "" {
			t.Fatalf("no push was accepted: %v", errs)
		}
		for i, err := range errs {
			if err == nil {
				continue
			}
			var nl *core.NotLatestError
			if !errors.As(err, &nl) {
				t.Errorf("push %d: %v", i, err)
				continue
			}
			if nl.LatestVersionID != winner || !nl.BaseInLine || nl.MissingCount != 1 || len(nl.Missing) != 1 || nl.Missing[0].ID != winner {
				t.Errorf("push %d: %+v", i, nl)
			}
		}
		line := listAll(t, f.svc, f.owner, f.project.ID, "", 100)
		checkChain(t, line)
		if !slices.Equal(ids(line), []string{f.line[0].ID, f.line[1].ID, winner}) {
			t.Errorf("line %v", ids(line))
		}
		if p := f.projectRow(t); *p.LatestVersionID != winner {
			t.Errorf("latest %s, want %s", *p.LatestVersionID, winner)
		}
		if n := count(t, f.db, &core.AuditEntry{}, "action = ?", core.ActionVersionPush); n != 3 {
			t.Errorf("%d version.push entries", n)
		}

		// The same version, pushed by many at once.
		same := coretest.VersionOn(&winner, 500)
		created := make([]bool, n)
		for i := range n {
			wg.Go(func() {
				var res *core.PushResult
				res, errs[i] = f.svc.PushVersion(ctx, f.editor, f.project.ID, same)
				created[i] = res != nil && res.Created
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("same version, push %d: %v", i, err)
			}
		}
		if c := slices.Index(created, true); c < 0 || slices.Index(created[c+1:], true) >= 0 {
			t.Errorf("created %v: want exactly one", created)
		}
		if n := count(t, f.db, &core.AuditEntry{}, "action = ?", core.ActionVersionPush); n != 4 {
			t.Errorf("%d version.push entries", n)
		}
	})
}

// TestNotLatestMissing checks what a refused push says is missing: the
// versions after its base with who pushed each and when, the line from
// its first version when the base is not in it, and at most MaxMissing of
// them with the count of all.
func TestNotLatestMissing(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		// Versions pushed by three users at three times.
		for i, c := range []core.Caller{f.editor, f.groupEditor, f.admin} {
			f.clock.Advance(time.Minute)
			res, err := f.svc.PushVersion(ctx, c, f.project.ID, f.next(i))
			if err != nil {
				t.Fatal(err)
			}
			f.line = append(f.line, res.Version)
		}
		notLatest := func(base *string) *core.NotLatestError {
			t.Helper()
			_, err := f.svc.PushVersion(ctx, f.owner, f.project.ID, coretest.VersionOn(base, 77))
			var nl *core.NotLatestError
			if !errors.As(err, &nl) {
				t.Fatalf("push on %v: %v", base, err)
			}
			return nl
		}

		nl := notLatest(coretest.Ptr(f.line[0].ID))
		if nl.LatestVersionID != f.latest() || !nl.BaseInLine || nl.MissingCount != 3 || !sameVersions(nl.Missing, f.line[1:]) {
			t.Errorf("on the first version: %+v\nwant missing %+v", nl, f.line[1:])
		}
		if nl.Missing[0].PushedBy != f.editor.User.Ref() || !nl.Missing[2].PushedAt.Equal(clockAt.Add(3*time.Minute)) {
			t.Errorf("who and when: %+v", nl.Missing)
		}
		nl = notLatest(coretest.Ptr(f.line[2].ID))
		if !sameVersions(nl.Missing, f.line[3:]) || nl.MissingCount != 1 {
			t.Errorf("on the third version: %+v", nl)
		}
		for name, base := range map[string]*string{"no base": nil, "an unknown base": coretest.Ptr(strings.Repeat("c", 64))} {
			nl = notLatest(base)
			if nl.BaseInLine || nl.MissingCount != 4 || !sameVersions(nl.Missing, f.line) {
				t.Errorf("%s: %+v", name, nl)
			}
		}

		// A long line: the first MaxMissing after the base, and the count
		// of all.
		long := coretest.AddVersions(t, f.db, f.project, f.owner.User, core.MaxMissing+50, nil)
		nl = notLatest(coretest.Ptr(f.line[0].ID))
		if len(nl.Missing) != core.MaxMissing || nl.MissingCount != 3+core.MaxMissing+50 || nl.LatestVersionID != long[len(long)-1].ID {
			t.Errorf("long line: %d missing, count %d, latest %s", len(nl.Missing), nl.MissingCount, nl.LatestVersionID)
		}
		if !sameVersions(nl.Missing[:3], f.line[1:]) || nl.Missing[3].ID != long[0].ID || nl.Missing[core.MaxMissing-1].ID != long[core.MaxMissing-4].ID {
			t.Errorf("long line: the missing versions are not the first after the base")
		}
		nl = notLatest(coretest.Ptr(long[len(long)-3].ID))
		if len(nl.Missing) != 2 || nl.MissingCount != 2 {
			t.Errorf("near the end: %+v", nl)
		}
	})
}

// TestNotLatestDetailsHoldNoWriteLock checks that the details of a
// refused push are read after its write transaction ends: on SQLite
// another request writes meanwhile, which would wait for the push's write
// lock and fail after the busy timeout, and on Postgres the details are
// read in a read-only transaction.
func TestNotLatestDetailsHoldNoWriteLock(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		d.Options.BusyTimeout = 100 * time.Millisecond
		f := newLine(t, d, 2)
		ctx := context.Background()
		other, otherLine := coretest.PushLine(t, f.svc, f.owner, "other", 1)

		// The hook runs once, after the details' first read, of the
		// project's latest version.
		armed, ran := false, false
		hook := func(db *gorm.DB) {
			if sql := db.Statement.SQL.String(); !armed || !strings.HasPrefix(sql, "SELECT") || !strings.Contains(sql, "latest_version_id") {
				return
			}
			armed, ran = false, true
			if d.Options.Driver == core.DriverPostgres {
				var readOnly string
				if err := db.Session(&gorm.Session{NewDB: true}).Raw("SHOW transaction_read_only").Scan(&readOnly).Error; err != nil || readOnly != "on" {
					t.Errorf("the details are read with transaction_read_only %q (%v), want on", readOnly, err)
				}
				return
			}
			if _, err := f.svc.SetTag(ctx, f.owner, other.ID, core.SetTagRequest{Name: "meanwhile", VersionID: otherLine[0].ID}); err != nil {
				t.Errorf("another project's write while the details are read: %v", err)
			}
		}
		if err := f.db.Callback().Query().After("gorm:query").Register("test:not-latest", hook); err != nil {
			t.Fatal(err)
		}

		armed = true
		_, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, coretest.VersionOn(coretest.Ptr(f.line[0].ID), 77))
		armed = false
		var nl *core.NotLatestError
		if !errors.As(err, &nl) || nl.LatestVersionID != f.latest() || nl.MissingCount != 1 {
			t.Fatalf("a push on the first version: %v", err)
		}
		if !ran {
			t.Fatal("the hook did not run")
		}
	})
}

// TestListVersions checks the version list: the order of the bases,
// whatever the creation times, after, paging over a long line, and the
// cursors and parameters it refuses.
func TestListVersions(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		const n = 1200
		// Creation times run backwards, and repeat: they order nothing.
		rows := coretest.AddVersions(t, f.db, f.project, f.owner.User, n, func(i int) time.Time {
			return clockAt.Add(-time.Duration(i/3) * time.Second)
		})
		want := append([]string{f.line[0].ID}, make([]string, n)...)
		for i, r := range rows {
			want[i+1] = r.ID
		}

		for _, limit := range []int{core.MaxLimit, 7} {
			got := listAll(t, f.svc, f.viewer, f.project.ID, "", limit)
			if !slices.Equal(ids(got), want) {
				t.Fatalf("limit %d: %d versions, not the line", limit, len(got))
			}
			checkChain(t, got)
		}
		// The default limit.
		pg, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{})
		if err != nil || len(pg.Items) != core.DefaultLimit || pg.NextCursor == "" {
			t.Fatalf("default page: %d items, %v", len(pg.Items), err)
		}

		// after: only the versions that follow it, paged too.
		mid := want[600]
		if got := listAll(t, f.svc, f.viewer, f.project.ID, mid, 250); !slices.Equal(ids(got), want[601:]) {
			t.Errorf("after the middle: %d versions", len(got))
		}
		if got := listAll(t, f.svc, f.viewer, f.project.ID, want[n-20], 1); !slices.Equal(ids(got), want[n-19:]) {
			t.Errorf("one by one near the end: %d versions", len(got))
		}
		if got := listAll(t, f.svc, f.viewer, f.project.ID, want[len(want)-1], 10); len(got) != 0 {
			t.Errorf("after the latest: %v", ids(got))
		}
		if got := listAll(t, f.svc, f.viewer, f.project.ID, want[0], core.MaxLimit); !slices.Equal(ids(got), want[1:]) {
			t.Errorf("after the first: %d versions", len(got))
		}

		// A version pushed between two pages shows on the last.
		limit, from := 300, want[800]
		first, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{After: from, Page: core.PageRequest{Limit: &limit}})
		if err != nil {
			t.Fatal(err)
		}
		pushed, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, coretest.VersionOn(coretest.Ptr(want[len(want)-1]), 9999))
		if err != nil {
			t.Fatal(err)
		}
		rest, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{After: from, Page: core.PageRequest{Limit: &limit, Cursor: first.NextCursor}})
		if err != nil || rest.NextCursor != "" {
			t.Fatalf("%v, next %q", err, rest.NextCursor)
		}
		if got := append(ids(first.Items), ids(rest.Items)...); !slices.Equal(got, append(slices.Clone(want[801:]), pushed.Version.ID)) {
			t.Errorf("a read across a push: %d versions", len(got))
		}

		// Refusals.
		other, _ := coretest.PushLine(t, f.svc, f.owner, "other", 3)
		otherCursor, err := f.svc.ListVersions(ctx, f.owner, other.ID, core.ListVersionsRequest{Page: core.PageRequest{Limit: coretest.IntPtr(1)}})
		if err != nil {
			t.Fatal(err)
		}
		projectsCursor, err := f.svc.VisibleProjects(ctx, f.owner, core.PageRequest{Limit: coretest.IntPtr(1)})
		if err != nil {
			t.Fatal(err)
		}
		afterCursor, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{After: mid, Page: core.PageRequest{Limit: coretest.IntPtr(1)}})
		if err != nil {
			t.Fatal(err)
		}
		forged := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"l":"versions/%s/","k":["%s"]}`, f.project.ID, strings.Repeat("d", 64)))
		for _, c := range []struct {
			name  string
			req   core.ListVersionsRequest
			param string
		}{
			{"another project's cursor", core.ListVersionsRequest{Page: core.PageRequest{Cursor: otherCursor.NextCursor}}, "cursor"},
			{"the project list's cursor", core.ListVersionsRequest{Page: core.PageRequest{Cursor: projectsCursor.NextCursor}}, "cursor"},
			{"a cursor of another after", core.ListVersionsRequest{Page: core.PageRequest{Cursor: afterCursor.NextCursor}}, "cursor"},
			{"a cursor of another after, with after", core.ListVersionsRequest{After: mid, Page: core.PageRequest{Cursor: first.NextCursor}}, "cursor"},
			{"a cursor of an after, with none", core.ListVersionsRequest{Page: core.PageRequest{Cursor: first.NextCursor}}, "cursor"},
			{"a cursor on a version not in the line", core.ListVersionsRequest{Page: core.PageRequest{Cursor: forged}}, "cursor"},
			{"garbage", core.ListVersionsRequest{Page: core.PageRequest{Cursor: "!!"}}, "cursor"},
			{"limit 0", core.ListVersionsRequest{Page: core.PageRequest{Limit: coretest.IntPtr(0)}}, "limit"},
			{"limit too high", core.ListVersionsRequest{Page: core.PageRequest{Limit: coretest.IntPtr(core.MaxLimit + 1)}}, "limit"},
		} {
			_, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, c.req)
			var ip *core.InvalidParameterError
			if !errors.As(err, &ip) || ip.Name != c.param || !errors.Is(err, core.ErrInvalidParameter) {
				t.Errorf("%s: got %v, want an invalid %s", c.name, err, c.param)
			}
		}
		// An after that is not in the line is a version that is not found,
		// not a project.
		for _, after := range []string{strings.Repeat("e", 64), otherCursor.Items[0].ID, otherCursor.Items[0].ID + "x"} {
			_, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{After: after})
			var vnf *core.VersionNotFoundError
			if !errors.As(err, &vnf) || vnf.VersionID != after || vnf.ProjectID != f.project.ID || !errors.Is(err, core.ErrNotFound) {
				t.Errorf("after %s: got %v, want a version that is not found", after, err)
			}
		}
		// The same after with its cursor continues.
		cont, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{After: mid, Page: core.PageRequest{Limit: coretest.IntPtr(1), Cursor: afterCursor.NextCursor}})
		if err != nil || len(cont.Items) != 1 || cont.Items[0].ID != want[602] {
			t.Errorf("continuing after: %v, %v", ids(cont.Items), err)
		}
	})
}

// TestVersionReadRoles checks who can read a line and a version: every
// role and an admin; not someone with no role. A project that does not
// exist is not found, and so is a version that is not in the line.
func TestVersionReadRoles(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		for _, c := range []struct {
			name   string
			caller core.Caller
			want   error
		}{
			{"view", f.viewer, nil},
			{"edit", f.editor, nil},
			{"group edit", f.groupEditor, nil},
			{"owner", f.owner, nil},
			{"admin", f.admin, nil},
			{"none", f.none, core.ErrForbidden},
		} {
			pg, err := f.svc.ListVersions(ctx, c.caller, f.project.ID, core.ListVersionsRequest{})
			if !errors.Is(err, c.want) || (c.want == nil && len(pg.Items) != 2) {
				t.Errorf("%s: list %v, %v", c.name, pg, err)
			}
			v, err := f.svc.GetVersion(ctx, c.caller, f.project.ID, f.line[1].ID)
			if !errors.Is(err, c.want) || (c.want == nil && (!sameVersion(v.VersionSummary, f.line[1]) || v.Manifest != coretest.Manifest("demo", 1) || v.Lock != coretest.Lock(1))) {
				t.Errorf("%s: get %+v, %v", c.name, v, err)
			}
		}
		if _, err := f.svc.ListVersions(ctx, f.admin, uuid.New(), core.ListVersionsRequest{}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("list of no project: %v", err)
		}
		if _, err := f.svc.GetVersion(ctx, f.admin, uuid.New(), f.line[0].ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("get in no project: %v", err)
		}
		if _, err := f.svc.GetVersion(ctx, f.viewer, f.project.ID, strings.Repeat("f", 64)); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("get of no version: %v", err)
		}
		// A version of another project is not in this line.
		other, line := coretest.PushLine(t, f.svc, f.owner, "other", 2)
		if _, err := f.svc.GetVersion(ctx, f.owner, f.project.ID, line[1].ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("get of another project's version: %v", err)
		}
		_ = other
	})
}

// TestVersionsFailedEntryRollsBack checks that a first push and a push do
// not happen when their entry cannot be written.
func TestVersionsFailedEntryRollsBack(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		fail := failAuditInserts(t, f.db)
		fail.Store(true)
		before := map[string]int64{}
		tables := map[string]any{"projects": &core.Project{}, "shares": &core.ProjectShare{}, "versions": &core.ProjectVersion{}, "records": &core.ProjectPublication{}, "entries": &core.AuditEntry{}}
		for name, m := range tables {
			before[name] = count(t, f.db, m)
		}

		v := coretest.VersionOn(nil, 1)
		v.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "h", Repository: "r", Tag: "t"}, Digest: "d"}}
		if _, err := f.svc.CreateProject(ctx, f.owner, core.CreateProjectRequest{Name: "new", Version: v}); err == nil || !strings.Contains(err.Error(), "the audit insert failed") {
			t.Errorf("first push with the entry failing: %v", err)
		}
		next := f.next(1)
		next.Publications = v.Publications
		if _, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, next); err == nil {
			t.Error("push with the entry failing: want an error")
		}
		for name, m := range tables {
			if n := count(t, f.db, m); n != before[name] {
				t.Errorf("%s: %d rows, want %d", name, n, before[name])
			}
		}
		if p := f.projectRow(t); *p.LatestVersionID != f.latest() || !p.UpdatedAt.Equal(clockAt) {
			t.Errorf("the project changed: %+v", p)
		}

		fail.Store(false)
		if _, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, next); err != nil {
			t.Errorf("push after: %v", err)
		}
	})
}
