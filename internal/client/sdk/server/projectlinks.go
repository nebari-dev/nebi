package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// LinkRef is one link of a local project as a list of local projects shows
// it: the link, and whether its server is the connected one. It is what
// the client API returns as a project's server_links
// (https://github.com/nebari-dev/nebi/issues/733, "Client data model", and
// assumption 56 of https://github.com/nebari-dev/nebi/issues/734): sdk/local
// does not know about links, so the composition roots join the two.
type LinkRef struct {
	ProjectLink
	// Active is true when the link's server is the connected one.
	Active bool `json:"active"`
}

// ProjectLinks returns the links of the local projects projectIDs, or of
// every project when projectIDs is nil, by project ID, each ordered by
// server URL. A project with no link has no entry. It reads this machine's
// database only, in one read: it never contacts a server, and works with no
// connection, when every link is inactive.
func (s *Service) ProjectLinks(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID][]LinkRef, error) {
	var (
		conn  *Connection
		links []ProjectLink
	)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		if conn, err = readConnection(tx); err != nil && !errors.Is(err, ErrNotConnected) {
			return err
		}
		q := tx.Order("project_id, server_url")
		if projectIDs != nil {
			if len(projectIDs) == 0 {
				return nil
			}
			q = q.Where("project_id IN ?", projectIDs)
		}
		if err := q.Find(&links).Error; err != nil {
			return fmt.Errorf("reading the server links of local projects: %w", err)
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID][]LinkRef)
	for _, l := range links {
		out[l.ProjectID] = append(out[l.ProjectID], LinkRef{ProjectLink: l, Active: conn != nil && l.ServerURL == conn.URL})
	}
	return out, nil
}

// NormalizeURL returns the normalized form of a server URL, as Probe and
// Connect normalize it and a link stores it (ProjectLink.ServerURL), so a
// caller can compare what a user typed with a link's URL without a call to
// the server. A URL that does not normalize is ErrInvalidURL; the error
// does not repeat raw.
func NormalizeURL(raw string) (string, error) {
	u, err := normalizeURL(raw)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// GetLink returns the link linkID of the local project projectID, as it is
// stored, or ErrLinkNotFound when the project has no link with that ID: a
// link of another project is not found. It reads the link's row only: it
// never contacts a server, and does not compute the sync state, so a
// caller can check that a link is the project's before it removes it
// (Unlink) even when the copy of the server's line cannot be read.
func (s *Service) GetLink(ctx context.Context, projectID, linkID uuid.UUID) (*ProjectLink, error) {
	link, err := linkByID(s.db.WithContext(ctx), linkID)
	if err != nil {
		return nil, err
	}
	if link == nil || link.ProjectID != projectID {
		return nil, fmt.Errorf("%w: project %s has no link %s", ErrLinkNotFound, projectID, linkID)
	}
	return link, nil
}
