package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// ErrLinkNotFound: Unlink was given the ID of no link. A link that was
// removed, or deleted with its project, is not found either.
var ErrLinkNotFound = errors.New("no server link has that ID")

// LinkDetails is one link of a local project, with what this machine knows
// about the other end (the "Server links" section of
// https://github.com/nebari-dev/nebi/issues/734). Every field comes from
// this machine's database.
type LinkDetails struct {
	// Link holds the server URL, the server project's ID and name (as last
	// read, so also after a disconnect and after the project is gone), when
	// its line was last read (SyncedAt), and whether the server project is
	// gone or no longer shared (Status, and StatusAt since when).
	Link ProjectLink `json:"link"`
	// Active is true when the link's server is the connected one.
	Active bool `json:"active"`
	// ServerProject is the server project as the copy of the server
	// project list last read it: its owners and the user's role. Nil when
	// the copy does not hold it (after a disconnect, when access was
	// removed or the project was deleted, before the list was first read)
	// and when the link is not active, since the copy holds the projects of
	// the connected server only.
	ServerProject *ServerProject `json:"server_project,omitempty"`
	// Sync is the project's sync state, "gone" and "denied" included, as
	// GetSync returns it. Nil when the link is not active: only the link to
	// the connected server has a sync state.
	Sync *ProjectSync `json:"sync,omitempty"`
	// ServerVersions is how many versions the copy of the server's line
	// holds.
	ServerVersions int `json:"server_versions"`
}

// ListLinks returns the links of a local project, ordered by server URL. A
// project has at most one link per server URL, so it has more than one only
// when it was pushed to or imported from several servers over time. The
// list is empty, not nil, for a project with no link.
//
// It reads this machine only: the links, the copies of the servers' lines
// and the local versions. It never contacts a server, and works with no
// connection, when every link is inactive. It returns local.ErrNotFound for
// an unknown project.
//
// Every link the project has is in the answer, also when the connection
// changes while it is read: the links, the copies' sizes and the copy of
// the server project list are read in one transaction, and the active link
// is the one whose sync state was computed. A link whose sync state could
// not be computed against the connection, because the connection changed
// in between, is returned as inactive.
func (s *Service) ListLinks(ctx context.Context, projectID uuid.UUID) ([]LinkDetails, error) {
	var (
		conn     *Connection
		links    []ProjectLink
		counts   = map[uuid.UUID]int{}
		projects = map[string]*ServerProject{}
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&local.Project{}).Where("id = ?", projectID).Count(&n).Error; err != nil {
			return fmt.Errorf("checking project %s: %w", projectID, err)
		}
		if n == 0 {
			return fmt.Errorf("%w: project %s", local.ErrNotFound, projectID)
		}
		var err error
		if conn, err = readConnection(tx); err != nil && !errors.Is(err, ErrNotConnected) {
			return err
		}
		if err := tx.Where("project_id = ?", projectID).Order("server_url").Find(&links).Error; err != nil {
			return fmt.Errorf("reading the server links of project %s: %w", projectID, err)
		}
		var sizes []struct {
			LinkID uuid.UUID
			N      int
		}
		if err := tx.Model(&ServerVersion{}).Select("link_id, COUNT(*) AS n").
			Where("link_id IN (?)", tx.Model(&ProjectLink{}).Select("id").Where("project_id = ?", projectID)).
			Group("link_id").Scan(&sizes).Error; err != nil {
			return fmt.Errorf("counting the copies of the servers' lines: %w", err)
		}
		for _, c := range sizes {
			counts[c.LinkID] = c.N
		}
		// The copy of the server project list holds the projects of the
		// connected server only.
		var ids []string
		for _, l := range links {
			if conn != nil && l.ServerURL == conn.URL {
				ids = append(ids, l.ServerProjectID)
			}
		}
		if len(ids) == 0 {
			return nil
		}
		var rows []ServerProject
		if err := tx.Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return fmt.Errorf("reading the copy of the server project list: %w", err)
		}
		for i := range rows {
			if rows[i].Owners == nil {
				rows[i].Owners = []string{}
			}
			projects[rows[i].ID] = &rows[i]
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}

	var view *syncView
	if conn != nil && slices.ContainsFunc(links, func(l ProjectLink) bool { return l.ServerURL == conn.URL }) {
		if view, err = s.loadView(ctx, projectID); err != nil {
			return nil, err
		}
	}
	out := make([]LinkDetails, 0, len(links))
	for _, r := range links {
		d := LinkDetails{Link: r, ServerVersions: counts[r.ID]}
		if view != nil && view.link != nil && view.link.ID == r.ID {
			d.Active = true
			if d.Sync, err = s.projectSync(ctx, view); err != nil {
				return nil, err
			}
			// The view read the link and its copy in one transaction:
			// report what the sync state was computed from.
			d.Link, d.ServerVersions = *view.link, len(view.line)
			if r.ServerURL == conn.URL {
				d.ServerProject = projects[r.ServerProjectID]
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// Unlink removes a link: in one transaction it deletes the link and its copy
// of the server's line, with the copy's tags and publication records
// (deleteLink). No version, tag, file or installed environment changes here,
// and nothing is sent to the server, so the server project and its records
// stay as they are. It works on an inactive link, and on a link the last
// refresh found gone or denied.
//
// The project then reads as not linked on that server: a version that was
// on the server can be deleted here again (CheckVersionDelete), and a push
// creates a new server project (a first push).
//
// It is refused with a *local.BusyError (local.ErrProjectBusy) while a job of
// the project is pending or running, or its import has not ended, so a
// link is not removed under a push, a pull or a rebase. The check and the
// delete run under the lock sdk/local holds to submit a job, so no job can
// start in between. It returns ErrLinkNotFound when no link has that ID,
// also when the link was removed, or deleted with its project, before the
// delete ran.
func (s *Service) Unlink(ctx context.Context, linkID uuid.UUID) error {
	if s.local == nil {
		return errNoLocal
	}
	db := s.db.WithContext(ctx)
	link, err := linkByID(db, linkID)
	if err != nil {
		return err
	}
	if link == nil {
		return fmt.Errorf("%w: %s", ErrLinkNotFound, linkID)
	}
	err = s.local.WhenIdle(ctx, link.ProjectID, func() error {
		return db.Transaction(func(tx *gorm.DB) error {
			current, err := linkByID(tx, linkID)
			if err != nil {
				return err
			}
			if current == nil {
				return fmt.Errorf("%w: %s", ErrLinkNotFound, linkID)
			}
			return deleteLink(tx, linkID)
		})
	})
	if errors.Is(err, local.ErrNotFound) {
		// The project was deleted after the link was read, and its links
		// with it (DeleteLinks).
		return fmt.Errorf("%w: %s", ErrLinkNotFound, linkID)
	}
	return err
}

// CountLinkedProjects returns how many local projects have a link to a
// project on the server at serverURL, active or not. It is the count a
// caller shows when a connect replaces the connection to that server: those
// projects stop syncing until this machine connects to it again. It never
// contacts a server. A serverURL that does not normalize is ErrInvalidURL.
func (s *Service) CountLinkedProjects(ctx context.Context, serverURL string) (int, error) {
	u, err := normalizeURL(serverURL)
	if err != nil {
		return 0, err
	}
	var n int64
	err = s.db.WithContext(ctx).Model(&ProjectLink{}).Where("server_url = ?", u.String()).
		Distinct("project_id").Count(&n).Error
	if err != nil {
		return 0, fmt.Errorf("counting the projects linked to %s: %w", u.Host(), err)
	}
	return int(n), nil
}
