package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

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
	// Owners are the usernames of the project's owners. Never nil.
	Owners []string `gorm:"type:text;serializer:json" json:"owners"`
	Role   Role     `gorm:"not null" json:"role"`
	// LatestVersionID is the last version in the project's line.
	LatestVersionID   string    `gorm:"type:text;not null" json:"latest_version_id"`
	LatestDescription string    `gorm:"type:text" json:"latest_description,omitempty"`
	LatestPushedBy    string    `json:"latest_pushed_by"`
	LatestPushedAt    time.Time `json:"latest_pushed_at"`
	VersionCount      int       `gorm:"not null" json:"version_count"`
	CreatedAt         time.Time `json:"created_at"`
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

// ServerProjectList is the copy of the server project list.
type ServerProjectList struct {
	// Projects are ordered by name, ignoring case, and then by ID. Never
	// nil.
	Projects []ServerProjectSummary `json:"projects"`
	// SyncedAt is Connection.ProjectsSyncedAt: nil until the first refresh
	// that succeeded.
	SyncedAt *time.Time `json:"synced_at,omitempty"`
}

// ListServerProjectsOptions narrows ListServerProjects.
type ListServerProjectsOptions struct {
	// Search keeps the projects whose name contains it, ignoring case and
	// surrounding spaces. Empty keeps all of them.
	Search string
}

// maxProjectPages bounds the pages a refresh reads: at pageLimit projects
// a page, 100,000 projects. A server that keeps returning a cursor past it
// is not one this client can use.
const maxProjectPages = 200

// versionIDPattern is the form of a version ID: the hex SHA-256 of
// artifact.VersionID.
var versionIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ListServerProjects reads this machine's copy of the server project list.
// It never contacts the server, also when the copy is old, the server is
// down or the credentials have expired (the connection then has
// AuthExpired). The copy is empty, and SyncedAt nil, until the first
// refresh. It returns ErrNotConnected when there is no connection.
//
// Search keeps the projects whose name contains opts.Search, ignoring case
// and the spaces around the query; an empty or blank query keeps all of
// them. The list is not paged: the caller has the whole copy.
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
		linked, err := linkedLocalProjects(tx, conn.URL, nil)
		if err != nil {
			return err
		}
		out = &ServerProjectList{Projects: summaries(rows, linked), SyncedAt: conn.ProjectsSyncedAt}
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
			r.Owners = []string{}
		}
		out[i] = ServerProjectSummary{ServerProject: r, LocalProjects: refs}
	}
	return out
}

// RefreshServerProjects reads the whole server project list from the
// server, replaces this machine's copy with it and returns the copy, as
// ListServerProjects returns it with no search.
//
// It first verifies the connection (Verify), which updates who the user
// is. Then it reads every page of the list, and replaces the copy and sets
// the connection's ProjectsSyncedAt in one transaction. ProjectsSyncedAt is
// the time the read started: the copy holds at least what the server had
// then. A refresh that started earlier than the one whose copy is stored
// changes nothing, so a slow refresh cannot overwrite a newer one, in this
// process or another. If the verification or any page fails, or the server
// answers something that is not the spec's list, the copy and
// ProjectsSyncedAt stay as they were and the call returns the error:
// ErrNotConnected, ErrAuthExpired, ErrUnreachable or ErrUnsupportedServer
// (which wraps the *ServerError of a refusal), or the secret store's
// errors. A connection that was replaced or removed while the list was read
// is ErrNotConnected, and its list is not stored.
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
// A refresh is a direct call, not a job: it belongs to no project.
func (s *Service) RefreshServerProjects(ctx context.Context) (*ServerProjectList, error) {
	if _, err := s.Verify(ctx); err != nil {
		return nil, err
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	started := s.now().UTC().Truncate(time.Microsecond)
	rows, err := s.readProjects(ctx, c)
	if err != nil {
		return nil, err
	}
	stored, err := s.storeProjects(ctx, c, started, rows)
	if err != nil {
		return nil, err
	}
	if stored {
		s.refreshLinks(ctx, c, rows)
	}
	return s.ListServerProjects(ctx, ListServerProjectsOptions{})
}

// readProjects reads every page of the server project list, checking each
// entry. A server that repeats a cursor, or returns more than
// maxProjectPages pages, is ErrUnsupportedServer.
func (s *Service) readProjects(ctx context.Context, c *apiClient) ([]ServerProject, error) {
	var (
		out    []ServerProject
		cursor *string
	)
	seen := map[string]bool{}
	cursors := map[string]bool{}
	for page := 0; ; page++ {
		if page == maxProjectPages {
			return nil, fmt.Errorf("%w: %s returned more than %d pages of projects", ErrUnsupportedServer, c.host, maxProjectPages)
		}
		limit := pageLimit
		resp, err := c.api.ListProjectsWithResponse(ctx, &serverapi.ListProjectsParams{Limit: &limit, Cursor: cursor})
		list, err := decoded(c, resp, err, func() *serverapi.ProjectList { return resp.JSON200 })
		if err != nil {
			return nil, listError(c, err)
		}
		if list.Projects == nil {
			// The spec's list is never null. An answer without one, such as
			// a 200 {} from something that is not the server, must not
			// empty the copy.
			return nil, fmt.Errorf("%w: %s answered a page with no project list", ErrUnsupportedServer, c.host)
		}
		for _, p := range list.Projects {
			row, err := serverProjectOf(c.host, p)
			if err != nil {
				return nil, err
			}
			if seen[row.ID] {
				return nil, fmt.Errorf("%w: %s listed project %s twice", ErrUnsupportedServer, c.host, row.ID)
			}
			seen[row.ID] = true
			out = append(out, row)
		}
		next := list.NextCursor
		if next == "" {
			return out, nil
		}
		if cursors[next] {
			return nil, fmt.Errorf("%w: %s returned a page cursor it had returned before", ErrUnsupportedServer, c.host)
		}
		cursors[next] = true
		cursor = &next
	}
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

// serverProjectOf checks a project the server returned and returns its row
// in the copy. The ID has to be a UUID, the name a valid project name
// (assumption 38 of https://github.com/nebari-dev/nebi/issues/734), the
// role one of the three, the latest version ID a version ID and the
// version count at least 1: an entry that breaks one is a server this
// client cannot use. Users are stored by username: a UserRef holds no
// email.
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
	owners := make([]string, 0, len(p.Owners))
	for _, o := range p.Owners {
		owners = append(owners, o.Username)
	}
	return ServerProject{
		ID:                p.ID,
		Name:              p.Name,
		Owners:            owners,
		Role:              role,
		LatestVersionID:   p.LatestVersion.ID,
		LatestDescription: p.LatestVersion.Description,
		LatestPushedBy:    p.LatestVersion.PushedBy.Username,
		LatestPushedAt:    p.LatestVersion.PushedAt.UTC(),
		VersionCount:      p.VersionCount,
		CreatedAt:         p.CreatedAt.UTC(),
	}, nil
}

// copyFor begins a write of the copy in tx: it takes the database's write
// lock, and returns the stored connection after checking that it is still
// the one c is for. A connection that was replaced or removed is
// ErrNotConnected: what was read through it belongs to no stored
// connection.
//
// The lock is taken first, with an update of the connection's row that
// changes nothing, so a transaction that meets another writer waits for it
// (SQLite's busy timeout) instead of failing as one does that read first
// and then asks to write.
func copyFor(tx *gorm.DB, c *apiClient) (*Connection, error) {
	res := tx.Exec("UPDATE "+Connection{}.TableName()+" SET id = id WHERE id = ?", c.conn.ID)
	if res.Error != nil {
		return nil, fmt.Errorf("locking the server connection: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, errConnectionGone(c.host)
	}
	conn, err := readConnection(tx)
	if errors.Is(err, ErrNotConnected) || (err == nil && conn.ID != c.conn.ID) {
		return nil, errConnectionGone(c.host)
	}
	return conn, err
}

// storeProjects replaces the copy with rows and sets ProjectsSyncedAt to
// started, in one transaction, unless the stored copy is from a refresh
// that started later: then it changes nothing and returns false. The same
// transaction writes the projects' names to the links on the connection's
// server.
func (s *Service) storeProjects(ctx context.Context, c *apiClient, started time.Time, rows []ServerProject) (bool, error) {
	stored := false
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		conn, err := copyFor(tx, c)
		if err != nil {
			return err
		}
		if conn.ProjectsSyncedAt != nil && conn.ProjectsSyncedAt.After(started) {
			return nil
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
		if err := nameLinks(tx, conn.URL, rows); err != nil {
			return err
		}
		stored = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return stored, nil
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
// does not exist or cannot be viewed, its row is removed from the copy. The
// copy is not written when a refresh of the whole list that started later
// is stored, or the connection changed during the call. Links are not
// changed: a refresh of the list or of the project does that.
func (s *Service) GetServerProject(ctx context.Context, serverProjectID string) (*ServerProjectSummary, error) {
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	parsed, err := uuid.Parse(serverProjectID)
	if err != nil {
		return nil, fmt.Errorf("%w: %.64q is not a server project ID", ErrServerProjectNotFound, serverProjectID)
	}
	serverProjectID = parsed.String()
	started := s.now().UTC().Truncate(time.Microsecond)
	resp, err := c.api.GetProjectWithResponse(ctx, serverProjectID)
	p, err := decoded(c, resp, err, func() *serverapi.Project { return resp.JSON200 })
	if err != nil {
		return nil, s.getProjectError(ctx, c, started, serverProjectID, err)
	}
	row, err := serverProjectOf(c.host, *p)
	if err != nil {
		return nil, err
	}
	if row.ID != serverProjectID {
		return nil, fmt.Errorf("%w: %s answered project %s for %s", ErrUnsupportedServer, c.host, row.ID, serverProjectID)
	}
	var out *ServerProjectSummary
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		conn, err := copyFor(tx, c)
		if err != nil {
			return err
		}
		if conn.ProjectsSyncedAt == nil || !conn.ProjectsSyncedAt.After(started) {
			if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
				return fmt.Errorf("storing server project %s in the copy of the list: %w", row.ID, err)
			}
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
// exist or cannot be viewed. The removal is bookkeeping, as a link's
// status is: it is written when the caller's context has ended.
func (s *Service) getProjectError(ctx context.Context, c *apiClient, started time.Time, id string, err error) error {
	var se *ServerError
	if !errors.As(err, &se) {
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
		if err != nil || (conn.ProjectsSyncedAt != nil && conn.ProjectsSyncedAt.After(started)) {
			return nil
		}
		return tx.Where("id = ?", id).Delete(&ServerProject{}).Error
	})
	if derr != nil {
		return errors.Join(err, fmt.Errorf("removing server project %s from the copy of the list: %w", id, derr))
	}
	return err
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
	_, err := s.RefreshServerProjects(ctx)
	return err
}
