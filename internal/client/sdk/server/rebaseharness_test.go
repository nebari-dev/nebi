package server

import (
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// otherLink records a link of the project to a project on another server,
// at url, whose copy of the line is versions, the first first, as a push to
// that server and a refresh while it was the connected one leave it. The
// link is inactive while the harness is connected to its own server.
func (h *linkHarness) otherLink(projectID uuid.UUID, url string, versions ...*local.ProjectVersion) *ProjectLink {
	h.t.Helper()
	var l *ProjectLink
	h.withDB(func(tx *gorm.DB) error {
		var err error
		l, err = createLink(tx, newLink{ProjectID: projectID, ServerURL: url, ServerProjectID: uuid.NewString(), ServerProjectName: "elsewhere"}, h.clock.Now())
		if err != nil {
			return err
		}
		line := make([]ServerVersion, len(versions))
		for i, v := range versions {
			line[i] = ServerVersion{
				ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
				Description: v.Description, CreatedAt: v.CreatedAt, PushedBy: v.Author, PushedAt: v.CreatedAt,
			}
		}
		_, err = applyLine(tx, l, nil, line)
		return err
	})
	return l
}

// copyRowOther returns one row of a link's copy of the line, without its
// files.
func (h *linkHarness) copyRowOther(linkID uuid.UUID, id string) ServerVersion {
	h.t.Helper()
	sv := h.copyRow(linkID, id)
	sv.Manifest, sv.Lock = "", ""
	return sv
}
