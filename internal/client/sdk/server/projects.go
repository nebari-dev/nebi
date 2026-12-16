package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
)

// The copy of the server project list
// (https://github.com/nebari-dev/nebi/issues/734, "Server project list"):
// this machine's copy of the projects the signed-in user can view on the
// connected server, read whole by RefreshServerProjects and answered from
// by ListServerProjects without a network call.

// Role is the signed-in user's role on a server project.
type Role string

const (
	RoleOwner Role = "owner"
	RoleEdit  Role = "edit"
	RoleView  Role = "view"
)

// ServerProject is one project on the connected server, as last read. The
// table holds the projects of the current connection only: it is emptied
// in the transaction that replaces or removes the connection, and replaced
// whole by a refresh. Nothing references its rows: a link holds the server
// project's ID on its own.
type ServerProject struct {
	// ID is the project's ID on the server, a UUID.
	ID   string `gorm:"type:text;primaryKey" json:"id"`
	Name string `gorm:"not null;index" json:"name"`
	// Owners are the users and the groups with Owner on the project, users
	// first, each by name. Never nil.
	Owners []Subject `gorm:"type:text;serializer:json" json:"owners"`
	Role   Role      `gorm:"not null" json:"role"`
	// LatestVersionID is the last version in the project's line.
	LatestVersionID   string `gorm:"type:text;not null" json:"latest_version_id"`
	LatestDescription string `gorm:"type:text" json:"latest_description,omitempty"`
	LatestPushedBy    string `json:"latest_pushed_by"`
	// LatestPushedByID is the ID on the server of who pushed it.
	LatestPushedByID string    `gorm:"type:text" json:"latest_pushed_by_id"`
	LatestPushedAt   time.Time `json:"latest_pushed_at"`
	VersionCount     int       `gorm:"not null" json:"version_count"`
	CreatedAt        time.Time `json:"created_at"`
}

// TableName keeps the client table apart from the server's tables.
func (ServerProject) TableName() string { return "client_server_projects" }

// ErrServerProjectNotFound: GetServerProject, or an import, named a
// project that no project on the connected server has as its ID.
var ErrServerProjectNotFound = errors.New("no project on the server has that ID")

// LocalProjectRef names a local project linked to a server project.
type LocalProjectRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ServerProjectSummary is one row of the server project list.
type ServerProjectSummary struct {
	ServerProject
	// LocalProjects are the local projects linked to this server project
	// on the connected server, by name. Never nil.
	LocalProjects []LocalProjectRef `json:"local_projects"`
}

// ServerProjectList is a page of the copy of the server project list.
type ServerProjectList struct {
	// Projects are in the order of the list's sort. Never nil.
	Projects []ServerProjectSummary `json:"projects"`
	// SyncedAt is Connection.ProjectsSyncedAt: nil until the first refresh
	// that succeeded.
	SyncedAt *time.Time `json:"synced_at,omitempty"`
	// Next is where the next page starts, the position of the last project
	// of this one; nil on the last page.
	Next *ServerProjectPosition `json:"-"`
}

// ServerProjectSort is the order of the server project list.
type ServerProjectSort string

const (
	// SortNameAsc orders by name, ignoring case, A to Z. The default.
	SortNameAsc ServerProjectSort = "name_asc"
	// SortNameDesc orders by name, ignoring case, Z to A.
	SortNameDesc ServerProjectSort = "name_desc"
	// SortPushedNewest orders by when the latest version was pushed, the
	// most recent first.
	SortPushedNewest ServerProjectSort = "pushed_newest"
	// SortPushedOldest orders by when the latest version was pushed, the
	// earliest first.
	SortPushedOldest ServerProjectSort = "pushed_oldest"
)

// Valid reports whether s is one of the sorts.
func (s ServerProjectSort) Valid() bool {
	switch s {
	case SortNameAsc, SortNameDesc, SortPushedNewest, SortPushedOldest:
		return true
	}
	return false
}

// ServerProjectPosition is a place in the sorted list: the sort key of a
// project and its ID. A page that starts after it holds the projects
// that sort after it, whether or not that project is still in the copy.
type ServerProjectPosition struct {
	Name     string    `json:"n"`
	PushedAt time.Time `json:"t"`
	ID       string    `json:"i"`
}

// ListServerProjectsOptions narrows ListServerProjects.
type ListServerProjectsOptions struct {
	// Search keeps the projects whose name contains it, ignoring case and
	// surrounding spaces. Empty keeps all of them.
	Search string
	// Sort is the order; empty is SortNameAsc.
	Sort ServerProjectSort
	// Limit is the most projects of the page; 0 is no limit.
	Limit int
	// After starts the page after that position, the Next of the page
	// before; nil starts at the first project.
	After *ServerProjectPosition
}

// ListServerProjects reads this machine's copy of the server project list.
// It never contacts the server, also when the copy is old, the server is
// down or the credentials have expired (the connection then has
// AuthExpired). The copy is empty, and SyncedAt nil, until the first
// refresh. It returns ErrNotConnected when there is no connection.
//
// Search keeps the projects whose name contains opts.Search, ignoring case
// and the spaces around the query; an empty or blank query keeps all of
// them. The list is paged by keyset: a page starts after opts.After, in
// opts.Sort's order, so a project is on no two pages and none is skipped
// when the copy changes between them, other than one whose name or push
// time changed.
func (s *Service) ListServerProjects(ctx context.Context, opts ListServerProjectsOptions) (*ServerProjectList, error) {
	db := s.db.WithContext(ctx)
	var (
		out  *ServerProjectList
		rows []ServerProject
	)
	err := db.Transaction(func(tx *gorm.DB) error {
		conn, err := readConnection(tx)
		if err != nil {
			return err
		}
		if err := tx.Find(&rows).Error; err != nil {
			return fmt.Errorf("reading the copy of the server project list: %w", err)
		}
		rows = searchProjects(rows, opts.Search)
		rows, next := pageProjects(rows, opts)
		linked, err := linkedLocalProjects(tx, conn.URL, nil)
		if err != nil {
			return err
		}
		out = &ServerProjectList{Projects: summaries(rows, linked), SyncedAt: conn.ProjectsSyncedAt, Next: next}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// searchProjects keeps the rows whose name contains query, ignoring case
// and the spaces around query, and orders them by name, ignoring case, then
// by ID.
func searchProjects(rows []ServerProject, query string) []ServerProject {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]ServerProject, 0, len(rows))
	for _, r := range rows {
		if q == "" || strings.Contains(strings.ToLower(r.Name), q) {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// positionOf is the place of r in the sorted list.
func positionOf(r ServerProject) ServerProjectPosition {
	return ServerProjectPosition{Name: r.Name, PushedAt: r.LatestPushedAt, ID: r.ID}
}

// sortsBefore reports whether a sorts before b in sort's order: by name
// ignoring case, or by push time with a project that has none last both
// ways, and then by ID.
func sortsBefore(sort ServerProjectSort, a, b ServerProjectPosition) bool {
	switch sort {
	case SortPushedNewest, SortPushedOldest:
		if az, bz := a.PushedAt.IsZero(), b.PushedAt.IsZero(); az != bz {
			return bz
		}
		if !a.PushedAt.Equal(b.PushedAt) {
			if sort == SortPushedNewest {
				return a.PushedAt.After(b.PushedAt)
			}
			return a.PushedAt.Before(b.PushedAt)
		}
	default:
		if x, y := strings.ToLower(a.Name), strings.ToLower(b.Name); x != y {
			if sort == SortNameDesc {
				return x > y
			}
			return x < y
		}
	}
	return a.ID < b.ID
}

// pageProjects orders rows by opts.Sort, keeps those after opts.After and
// at most opts.Limit of them, and returns where the next page starts, nil
// when none follows.
func pageProjects(rows []ServerProject, opts ListServerProjectsOptions) ([]ServerProject, *ServerProjectPosition) {
	order := opts.Sort
	if order == "" {
		order = SortNameAsc
	}
	sort.SliceStable(rows, func(i, j int) bool { return sortsBefore(order, positionOf(rows[i]), positionOf(rows[j])) })
	if opts.After != nil {
		start := sort.Search(len(rows), func(i int) bool { return sortsBefore(order, *opts.After, positionOf(rows[i])) })
		rows = rows[start:]
	}
	if opts.Limit <= 0 || len(rows) <= opts.Limit {
		return rows, nil
	}
	rows = rows[:opts.Limit]
	next := positionOf(rows[len(rows)-1])
	return rows, &next
}

// linkedLocalProjects returns the local projects linked to each server
// project on the server at serverURL, by server project ID, each ordered by
// name. With ids set, only the links to those server projects are read.
func linkedLocalProjects(tx *gorm.DB, serverURL string, ids []string) (map[string][]LocalProjectRef, error) {
	var refs []struct {
		ServerProjectID string
		ID              uuid.UUID
		Name            string
	}
	q := tx.Table(ProjectLink{}.TableName()+" AS l").
		Select("l.server_project_id, p.id, p.name").
		Joins("JOIN "+local.Project{}.TableName()+" AS p ON p.id = l.project_id").
		Where("l.server_url = ?", serverURL)
	if ids != nil {
		q = q.Where("l.server_project_id IN ?", ids)
	}
	if err := q.Order("p.name, p.id").Scan(&refs).Error; err != nil {
		return nil, fmt.Errorf("reading the local projects linked to server projects: %w", err)
	}
	out := make(map[string][]LocalProjectRef)
	for _, r := range refs {
		out[r.ServerProjectID] = append(out[r.ServerProjectID], LocalProjectRef{ID: r.ID, Name: r.Name})
	}
	return out, nil
}

// summaries joins rows with the local projects linked to each.
func summaries(rows []ServerProject, linked map[string][]LocalProjectRef) []ServerProjectSummary {
	out := make([]ServerProjectSummary, len(rows))
	for i, r := range rows {
		refs := linked[r.ID]
		if refs == nil {
			refs = []LocalProjectRef{}
		}
		if r.Owners == nil {
			r.Owners = []Subject{}
		}
		out[i] = ServerProjectSummary{ServerProject: r, LocalProjects: refs}
	}
	return out
}

// Writing the copy of the list
//
// The copy is written by refreshes of the whole list and by
// GetServerProject, in this process or in another one over the same
// database, and none of them holds a lock across its requests to the
// server. Each reads the connection's ProjectsRevision before its first
// request to the server, and claims it (claimProjects) first in the
// transaction that writes the copy: the claim adds one, and fails with
// errProjectsChanged when another write moved it since. A write whose
// claim fails reads the server again, at most maxRefreshAttempts times.
// So an answer is never stored over one that another write stored after
// it was read: not a slow refresh over a newer one, and not a project
// that GetServerProject read before a refresh found it deleted. The order
// does not depend on the clock: ProjectsSyncedAt is only shown.
// Refreshes in one process wait for each other (Service.projectsMu), so
// only another process or a GetServerProject makes a refresh read again.

// errProjectsChanged: another write changed the copy of the server project
// list between the read of the server and the transaction that writes it.
var errProjectsChanged = errors.New("the copy of the server project list changed during the read")

// maxProjectListBytes bounds the bytes of the pages one refresh of the
// server project list reads, which it holds until it stores them. Each
// page is capped (Service.maxResponseBytes) and so are the number of
// pages and of entries (Service.pages), but a server could still send one
// entry per page with a field of many MiB. 256 MiB is far above a real
// list: 100,000 projects (maxListEntries) of a few KiB each. A list that
// is larger is ErrUnsupportedServer.
const maxProjectListBytes = 256 << 20

// RefreshServerProjects reads the whole server project list from the
// server, replaces this machine's copy with it and returns the copy, as
// ListServerProjects returns it with no search.
//
// It first verifies the connection (Verify), which updates who the user
// is. Then it reads every page of the list, and replaces the copy and sets
// the connection's ProjectsSyncedAt in one transaction. ProjectsSyncedAt is
// the time the read started, by this machine's clock, and is only shown.
// When another write stored the copy while the list was read, the list is
// read again (see "Writing the copy of the list"), so a slow refresh cannot
// overwrite a newer one, in this process or another; after
// maxRefreshAttempts reads the call fails with that error. Refreshes in
// one process run one after the other. If the verification or any page
// fails, or the server answers something that is not the spec's list, the
// copy and ProjectsSyncedAt stay as they were and the call returns the
// error: ErrNotConnected, ErrAuthExpired, ErrUnreachable or
// ErrUnsupportedServer (which wraps the *ServerError of a refusal), or the
// secret store's errors. A connection that was replaced or removed while
// the list was read is ErrNotConnected, and its list is not stored.
//
// The same transaction writes each server project's name to the links on
// this server whose project the list holds (ProjectLink.ServerProjectName).
// Then each such link whose project has another latest version than the
// link holds, or is marked gone or denied, and each link whose project the
// list does not hold, is refreshed as Refresh does: so the sync state of
// linked projects is brought up to date, a project that is shared again is
// marked ok, and one that was deleted or is no longer shared is marked gone
// or denied by the server's answer. Those refreshes do not fail the call:
// the list is stored. They stop at the first that finds the server
// unreachable or the credentials expired.
//
// A refresh is a direct call, not a job: it belongs to no project. It
// returns the page of the stored copy that page asks for, as
// ListServerProjects does.
func (s *Service) RefreshServerProjects(ctx context.Context, page ListServerProjectsOptions) (*ServerProjectList, error) {
	if _, err := s.Verify(ctx); err != nil {
		return nil, err
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.readAndStoreProjects(ctx, c)
	if err != nil {
		return nil, err
	}
	s.refreshLinks(ctx, c, rows)
	return s.ListServerProjects(ctx, page)
}

// readAndStoreProjects reads the list and stores it, reading again when
// another write stored the copy meanwhile, at most maxRefreshAttempts
// times. It holds s.projectsMu, and returns the rows it stored.
func (s *Service) readAndStoreProjects(ctx context.Context, c *apiClient) ([]ServerProject, error) {
	if err := s.projectsMu.lock(ctx); err != nil {
		return nil, err
	}
	defer s.projectsMu.unlock()
	// Read after the lock: a refresh that waited here would otherwise
	// claim the revision from before the one it waited for.
	revision, err := s.projectsRevision(ctx, c)
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		started := s.now().UTC().Truncate(time.Microsecond)
		rows, err := s.readProjects(ctx, c)
		if err != nil {
			return nil, err
		}
		err = s.storeProjects(ctx, c, revision, started, rows)
		if err == nil {
			return rows, nil
		}
		if !errors.Is(err, errProjectsChanged) {
			return nil, err
		}
		if attempt == maxRefreshAttempts {
			return nil, fmt.Errorf("%w (%d reads of the server in a row); refresh again", err, attempt)
		}
		if revision, err = s.projectsRevision(ctx, c); err != nil {
			return nil, err
		}
	}
}

// projectsRevision reads the ProjectsRevision of the connection c is for,
// before a read of the server that will be stored. A connection that was
// replaced or removed is ErrNotConnected.
func (s *Service) projectsRevision(ctx context.Context, c *apiClient) (int64, error) {
	conn, err := readConnection(s.db.WithContext(ctx))
	if errors.Is(err, ErrNotConnected) || (err == nil && conn.ID != c.conn.ID) {
		return 0, errConnectionGone(c.host)
	}
	if err != nil {
		return 0, err
	}
	return conn.ProjectsRevision, nil
}

// claimProjects adds one to the ProjectsRevision of connection connID in
// tx when it is still revision, and returns errProjectsChanged when it is
// not. Call it first in the transaction that writes the copy, after
// copyFor.
func claimProjects(tx *gorm.DB, connID uuid.UUID, revision int64) error {
	res := tx.Model(&Connection{}).Where("id = ? AND projects_revision = ?", connID, revision).
		UpdateColumn("projects_revision", gorm.Expr("projects_revision + 1"))
	if res.Error != nil {
		return fmt.Errorf("claiming the copy of the server project list: %w", res.Error)
	}
	if res.RowsAffected != 1 {
		return errProjectsChanged
	}
	return nil
}

// readProjects reads every page of the server project list, checking each
// entry. It pages as a read of a link's lists does (Service.pages): a
// server that sends a cursor it sent before, or pages past the bounds of
// one read (maxListPages pages, maxListEntries projects), is
// ErrUnsupportedServer, and so is one whose pages hold more than
// s.projectListBytes (maxProjectListBytes) in all.
func (s *Service) readProjects(ctx context.Context, c *apiClient) ([]ServerProject, error) {
	var out []ServerProject
	seen := map[string]bool{}
	var size int64
	err := s.pages(c, func(cursor *string) (int, string, error) {
		limit := pageLimit
		resp, err := c.api.ListProjectsWithResponse(ctx, &serverapi.ListProjectsParams{Limit: &limit, Cursor: cursor})
		list, err := decoded(c, resp, err, func() *serverapi.ProjectList { return resp.JSON200 })
		if err != nil {
			return 0, "", listError(c, err)
		}
		if size += int64(len(resp.Body)); size > s.projectListBytes {
			return 0, "", fmt.Errorf("%w: %s sent a project list of more than %d bytes", ErrUnsupportedServer, c.host, s.projectListBytes)
		}
		if list.Projects == nil {
			// The spec's list is never null. An answer without one, such as
			// a 200 {} from something that is not the server, must not
			// empty the copy.
			return 0, "", fmt.Errorf("%w: %s answered a page with no project list", ErrUnsupportedServer, c.host)
		}
		for _, p := range list.Projects {
			row, err := serverProjectOf(c.host, p)
			if err != nil {
				return 0, "", err
			}
			if seen[row.ID] {
				return 0, "", fmt.Errorf("%w: %s listed project %s twice", ErrUnsupportedServer, c.host, row.ID)
			}
			seen[row.ID] = true
			out = append(out, row)
		}
		return len(list.Projects), list.NextCursor, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// listError is the error of a page of the list that failed: a refusal of
// the server is ErrUnsupportedServer, wrapping the *ServerError; the
// errors of the connection are returned as they are.
func listError(c *apiClient, err error) error {
	var se *ServerError
	if errors.As(err, &se) {
		return fmt.Errorf("%w: %s did not answer the project list: %w", ErrUnsupportedServer, c.host, err)
	}
	return err
}

// maxUsernameBytes bounds a username in a server project: the owners and
// the user who pushed the latest version. The spec sets no bound on a
// username; the server cuts one to 255 bytes and may add a suffix of at
// most 17. The bound leaves room for a server that cuts it otherwise, and
// keeps a list of 100,000 projects small.
const maxUsernameBytes = 1024

// serverProjectOf checks a project the server returned and returns its row
// in the copy. The ID has to be a UUID, the name a valid project name
// (assumption 38 of https://github.com/nebari-dev/nebi/issues/734), the
// role one of the three, the owners not empty, the latest version ID a
// version ID, the version count at least 1, the creation and push times
// set, the description at most artifact.MaxDescriptionLen characters and
// each username at most maxUsernameBytes bytes, and the description and
// the usernames text the server can store (valid UTF-8, no NUL): an entry
// that breaks one is a server this client cannot use. Other control
// characters are kept as they are: the server stores them in a
// description, and a username is what the identity provider named the
// user, so a client escapes them where it shows them. Users are stored by
// username: a UserRef holds no email.
func serverProjectOf(host string, p serverapi.Project) (ServerProject, error) {
	bad := func(what string) (ServerProject, error) {
		return ServerProject{}, fmt.Errorf("%w: %s listed a project with %s", ErrUnsupportedServer, host, what)
	}
	if _, err := uuid.Parse(p.ID); err != nil {
		return bad(fmt.Sprintf("the ID %.64q, which is not a UUID", p.ID))
	}
	if err := artifact.CheckProjectName(p.Name); err != nil {
		return bad(fmt.Sprintf("the name %.64q, which is not a valid project name", p.Name))
	}
	role := Role(p.Role)
	switch role {
	case RoleOwner, RoleEdit, RoleView:
	default:
		return bad(fmt.Sprintf("the role %.16q", string(p.Role)))
	}
	if !versionIDPattern.MatchString(p.LatestVersion.ID) {
		return bad("a latest version ID that is not a version ID")
	}
	if p.VersionCount < 1 {
		return bad("no versions")
	}
	if len(p.Owners) == 0 {
		return bad("no owners")
	}
	if p.CreatedAt.IsZero() {
		return bad("no creation time")
	}
	if p.LatestVersion.PushedAt.IsZero() {
		return bad("a latest version with no push time")
	}
	if !storableText(p.LatestVersion.Description) {
		return bad("a latest description that is not valid UTF-8 text, or holds a NUL character")
	}
	if n := utf8.RuneCountInString(p.LatestVersion.Description); n > artifact.MaxDescriptionLen {
		return bad(fmt.Sprintf("a latest description of %d characters, more than %d", n, artifact.MaxDescriptionLen))
	}
	switch name := p.LatestVersion.PushedBy.Username; {
	case len(name) > maxUsernameBytes:
		return bad(fmt.Sprintf("a username of %d bytes, more than %d", len(name), maxUsernameBytes))
	case !storableText(name):
		return bad("a username that is not valid UTF-8 text, or holds a NUL character")
	}
	owners := make([]Subject, 0, len(p.Owners))
	for _, o := range p.Owners {
		owner, err := subjectOf(host, o)
		if err != nil {
			return ServerProject{}, err
		}
		owners = append(owners, owner)
	}
	return ServerProject{
		ID:                p.ID,
		Name:              p.Name,
		Owners:            owners,
		Role:              role,
		LatestVersionID:   p.LatestVersion.ID,
		LatestDescription: p.LatestVersion.Description,
		LatestPushedBy:    p.LatestVersion.PushedBy.Username,
		LatestPushedByID:  canonicalID(p.LatestVersion.PushedBy.ID),
		LatestPushedAt:    p.LatestVersion.PushedAt.UTC(),
		VersionCount:      p.VersionCount,
		CreatedAt:         p.CreatedAt.UTC(),
	}, nil
}

// storableText says whether s is text the server stores: valid UTF-8 with
// no NUL character. The server refuses or drops anything else.
func storableText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// copyFor begins a write of the copy in tx: it returns the stored
// connection after checking that it is still the one c is for. A
// connection that was replaced or removed is ErrNotConnected: what was read
// through it belongs to no stored connection. The client database begins
// every transaction with the write lock (setup.OpenDatabase), so the
// connection read here cannot change before tx commits.
func copyFor(tx *gorm.DB, c *apiClient) (*Connection, error) {
	conn, err := readConnection(tx)
	if errors.Is(err, ErrNotConnected) || (err == nil && conn.ID != c.conn.ID) {
		return nil, errConnectionGone(c.host)
	}
	return conn, err
}

// storeProjects replaces the copy with rows and sets ProjectsSyncedAt to
// started, in one transaction, when the connection's ProjectsRevision is
// still revision; errProjectsChanged when another write moved it. The same
// transaction writes the projects' names to the links on the connection's
// server.
func (s *Service) storeProjects(ctx context.Context, c *apiClient, revision int64, started time.Time, rows []ServerProject) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		conn, err := copyFor(tx, c)
		if err != nil {
			return err
		}
		if err := claimProjects(tx, conn.ID, revision); err != nil {
			return err
		}
		if err := deleteProjectCopy(tx); err != nil {
			return err
		}
		if len(rows) > 0 {
			if err := tx.CreateInBatches(rows, 100).Error; err != nil {
				return fmt.Errorf("storing the copy of the server project list: %w", err)
			}
		}
		if err := tx.Model(&Connection{}).Where("id = ?", conn.ID).Update("projects_synced_at", started).Error; err != nil {
			return fmt.Errorf("recording when the server project list was read: %w", err)
		}
		return nameLinks(tx, conn.URL, rows)
	})
}

// nameLinks writes, in tx, the name of each server project in rows to the
// links on the server at serverURL whose project it is, where the name
// differs (assumption 53 of https://github.com/nebari-dev/nebi/issues/734).
func nameLinks(tx *gorm.DB, serverURL string, rows []ServerProject) error {
	names := make(map[string]string, len(rows))
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	var links []ProjectLink
	if err := tx.Where("server_url = ?", serverURL).Find(&links).Error; err != nil {
		return fmt.Errorf("reading the links to %s: %w", serverURL, err)
	}
	for _, l := range links {
		name, ok := names[l.ServerProjectID]
		if !ok || name == l.ServerProjectName {
			continue
		}
		if err := tx.Model(&ProjectLink{}).Where("id = ?", l.ID).Update("server_project_name", name).Error; err != nil {
			return fmt.Errorf("recording the server project's name on link %s: %w", l.ID, err)
		}
	}
	return nil
}

// refreshLinks refreshes, as Refresh does, each link to the server of c
// whose project is not in rows, or is in rows with another latest version
// than the link holds, or is marked gone or denied. An error of one
// refresh does not stop the others, unless it says that the server cannot
// be reached, the credentials have expired, the connection is gone or the
// caller's context has ended.
func (s *Service) refreshLinks(ctx context.Context, c *apiClient, rows []ServerProject) {
	latest := make(map[string]string, len(rows))
	for _, r := range rows {
		latest[r.ID] = r.LatestVersionID
	}
	var links []ProjectLink
	if err := s.db.WithContext(ctx).Where("server_url = ?", c.conn.URL).Order("id").Find(&links).Error; err != nil {
		return
	}
	for i := range links {
		l := &links[i]
		if v, ok := latest[l.ServerProjectID]; ok && l.Status == linkOK && l.LatestVersionID != nil && *l.LatestVersionID == v {
			continue
		}
		err := s.refreshLink(ctx, c, l)
		if ctx.Err() != nil || errors.Is(err, ErrUnreachable) || errors.Is(err, ErrAuthExpired) || errors.Is(err, ErrNotConnected) {
			return
		}
	}
}

// GetServerProject reads one project from the connected server, updates
// its row in this machine's copy of the list, and returns it with the
// local projects linked to it. It is for a caller that has an ID and
// wants to check it before an import.
//
// It returns ErrNotConnected, ErrAuthExpired and ErrUnreachable from the
// connection, ErrServerProjectNotFound when no project on the server has
// that ID (an ID that is not a UUID is not looked up; one that is is looked
// up in its canonical form), ErrForbidden when
// the user cannot view it, and ErrUnsupportedServer when the answer is not
// a project in the spec's shape or is another project. Another refusal of
// the server is a *ServerError. When the server answers that the project
// does not exist or cannot be viewed, its row is removed from the copy.
// When another write stored the copy while the project was read, it is
// read again (see "Writing the copy of the list"); after
// maxRefreshAttempts reads the last answer is returned and the copy is
// left as the other writes made it. The copy is not written when the
// connection changed during the call. Links are not changed: a refresh of
// the list or of the project does that.
func (s *Service) GetServerProject(ctx context.Context, serverProjectID string) (*ServerProjectSummary, error) {
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	return s.getServerProject(ctx, c, serverProjectID)
}

// getServerProject is GetServerProject with c, the client for the stored
// connection. An import calls it with the client its job uses.
func (s *Service) getServerProject(ctx context.Context, c *apiClient, serverProjectID string) (*ServerProjectSummary, error) {
	parsed, err := uuid.Parse(serverProjectID)
	if err != nil {
		return nil, fmt.Errorf("%w: %.64q is not a server project ID", ErrServerProjectNotFound, serverProjectID)
	}
	serverProjectID = parsed.String()
	revision := c.conn.ProjectsRevision
	for attempt := 1; ; attempt++ {
		out, err := s.readServerProject(ctx, c, serverProjectID, revision, attempt == maxRefreshAttempts)
		if !errors.Is(err, errProjectsChanged) {
			return out, err
		}
		if revision, err = s.projectsRevision(ctx, c); err != nil {
			return nil, err
		}
	}
}

// readServerProject is one read of GetServerProject: it reads the project
// and writes its answer to the copy when the connection's
// ProjectsRevision is still revision. When it is not, it returns
// errProjectsChanged, unless last is set: then it writes nothing and
// returns the answer.
func (s *Service) readServerProject(ctx context.Context, c *apiClient, id string, revision int64, last bool) (*ServerProjectSummary, error) {
	resp, err := c.api.GetProjectWithResponse(ctx, id)
	p, err := decoded(c, resp, err, func() *serverapi.Project { return resp.JSON200 })
	if err != nil {
		return nil, s.getProjectError(ctx, c, revision, last, id, err)
	}
	row, err := serverProjectOf(c.host, *p)
	if err != nil {
		return nil, err
	}
	if row.ID != id {
		return nil, fmt.Errorf("%w: %s answered project %s for %s", ErrUnsupportedServer, c.host, row.ID, id)
	}
	var out *ServerProjectSummary
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		conn, err := copyFor(tx, c)
		if err != nil {
			return err
		}
		switch err := claimProjects(tx, conn.ID, revision); {
		case err == nil:
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return fmt.Errorf("storing server project %s in the copy of the list: %w", row.ID, err)
			}
		case !errors.Is(err, errProjectsChanged) || !last:
			return err
		}
		linked, err := linkedLocalProjects(tx, conn.URL, []string{row.ID})
		if err != nil {
			return err
		}
		out = &summaries([]ServerProject{row}, linked)[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// getProjectError maps the server's refusal of GET /projects/{id}, and
// removes the project's row from the copy when the server says it does not
// exist or cannot be viewed and the connection's ProjectsRevision is
// still revision. When it is not, it returns errProjectsChanged, so the
// project is read again, unless last is set: then the copy is left alone.
// The removal is bookkeeping, as a link's status is: it is written when
// the caller's context has ended. As for a link (linkError), only an
// answer in the server's error shape counts: a 404 or a 403 from a proxy
// in front of the server says nothing about the project, and is returned
// as the *ServerError it is.
func (s *Service) getProjectError(ctx context.Context, c *apiClient, revision int64, last bool, id string, err error) error {
	var se *ServerError
	if !errors.As(err, &se) || !se.fromBody {
		return err
	}
	switch {
	case se.Status == http.StatusNotFound && se.Code == string(serverapi.ErrorCodeNotFound):
		err = fmt.Errorf("%w: %s: project %s", ErrServerProjectNotFound, c.host, id)
	case se.Status == http.StatusForbidden && se.Code == string(serverapi.ErrorCodeForbidden):
		err = fmt.Errorf("%w: %s: project %s", ErrForbidden, c.host, id)
	case se.Status == http.StatusUnprocessableEntity && se.Code == string(serverapi.ErrorCodeInvalidParameter):
		return fmt.Errorf("%w: %s: project %s", ErrServerProjectNotFound, c.host, id)
	default:
		return err
	}
	derr := s.db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		conn, err := copyFor(tx, c)
		if err != nil {
			return nil
		}
		if err := claimProjects(tx, conn.ID, revision); err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&ServerProject{}).Error
	})
	switch {
	case derr == nil:
		return err
	case errors.Is(derr, errProjectsChanged):
		if last {
			return err
		}
		return derr
	default:
		return errors.Join(err, fmt.Errorf("removing server project %s from the copy of the list: %w", id, derr))
	}
}

// deleteProjectCopy empties the copy of the server project list in tx.
func deleteProjectCopy(tx *gorm.DB) error {
	if err := tx.Where("1 = 1").Delete(&ServerProject{}).Error; err != nil {
		return fmt.Errorf("emptying the copy of the server project list: %w", err)
	}
	return nil
}

// emptyProjectCopy empties this machine's copy of the server project list
// (client_server_projects). It runs inside tx, the transaction that
// replaces or deletes the connection, so the copy never outlives the
// connection it was read through: the list belongs to one user on one
// server (assumption 37 of https://github.com/nebari-dev/nebi/issues/734).
// The connection's ProjectsSyncedAt goes with the row it is on.
func (s *Service) emptyProjectCopy(tx *gorm.DB) error { return deleteProjectCopy(tx) }

// refreshProjectsAfterConnect refreshes the copy of the server project
// list after a successful Connect or sign-in, which then succeeds whatever
// this returns, and after a first push, which does not depend on it
// either (assumption 36 of https://github.com/nebari-dev/nebi/issues/734).
func (s *Service) refreshProjectsAfterConnect(ctx context.Context) error {
	_, err := s.RefreshServerProjects(ctx, ListServerProjectsOptions{Limit: 1})
	return err
}
