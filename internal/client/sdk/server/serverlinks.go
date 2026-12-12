package server

import (
	"context"
	"errors"
	"fmt"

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
func (s *Service) ListLinks(ctx context.Context, projectID uuid.UUID) ([]LinkDetails, error) {
	db := s.db.WithContext(ctx)
	var projects int64
	if err := db.Model(&local.Project{}).Where("id = ?", projectID).Count(&projects).Error; err != nil {
		return nil, fmt.Errorf("checking project %s: %w", projectID, err)
	}
	if projects == 0 {
		return nil, fmt.Errorf("%w: project %s", local.ErrNotFound, projectID)
	}
	conn, err := readConnection(db)
	if err != nil && !errors.Is(err, ErrNotConnected) {
		return nil, err
	}

	var links []ProjectLink
	if err := db.Where("project_id = ?", projectID).Order("server_url").Find(&links).Error; err != nil {
		return nil, fmt.Errorf("reading the server links of project %s: %w", projectID, err)
	}

	out := make([]LinkDetails, 0, len(links))
	for _, r := range links {
		d := LinkDetails{Link: r, Active: conn != nil && r.ServerURL == conn.URL}
		if !d.Active {
			var n int64
			if err := db.Model(&ServerVersion{}).Where("link_id = ?", r.ID).Count(&n).Error; err != nil {
				return nil, fmt.Errorf("counting the copy of the server's line: %w", err)
			}
			d.ServerVersions = int(n)
		} else {
			v, err := s.loadView(ctx, projectID)
			if err != nil {
				return nil, err
			}
			if v.link == nil || v.link.ID != r.ID {
				// The link was removed, or the connection changed, since
				// the links were read.
				continue
			}
			if d.Sync, err = s.projectSync(ctx, v); err != nil {
				return nil, err
			}
			// The view read the link and its copy in one transaction:
			// report what the sync state was computed from.
			d.Link, d.ServerVersions = *v.link, len(v.line)
			if d.ServerProject, err = listedProject(db, r.ServerProjectID); err != nil {
				return nil, err
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// listedProject returns the server project from the copy of the server
// project list, or nil when the copy does not hold it.
func listedProject(db *gorm.DB, id string) (*ServerProject, error) {
	var rows []ServerProject
	if err := db.Where("id = ?", id).Limit(1).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading server project %s from the copy of the server project list: %w", id, err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	if rows[0].Owners == nil {
		rows[0].Owners = []string{}
	}
	return &rows[0], nil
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
