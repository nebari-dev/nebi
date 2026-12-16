package apiconv

import (
	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// ServerProject returns p as the API's server project. Every server project
// the API and the CLI print goes through it, copying the fields one by one.
func ServerProject(p sdkserver.ServerProjectSummary) api.ServerProject {
	out := api.ServerProject{
		ID:                p.ID,
		Name:              p.Name,
		Owners:            ServerSubjects(p.Owners),
		Role:              string(p.Role),
		LatestVersionID:   p.LatestVersionID,
		LatestDescription: p.LatestDescription,
		LatestPushedBy:    p.LatestPushedBy,
		LatestPushedByID:  p.LatestPushedByID,
		LatestPushedAt:    p.LatestPushedAt,
		VersionCount:      p.VersionCount,
		CreatedAt:         p.CreatedAt,
		LocalProjects:     make([]api.LocalProjectRef, len(p.LocalProjects)),
	}
	for i, r := range p.LocalProjects {
		out.LocalProjects[i] = api.LocalProjectRef{ID: r.ID.String(), Name: r.Name}
	}
	return out
}

// ServerProjectList returns l as the body of GET /server/projects.
func ServerProjectList(l *sdkserver.ServerProjectList) api.ServerProjectList {
	out := api.ServerProjectList{Projects: make([]api.ServerProject, len(l.Projects)), SyncedAt: l.SyncedAt}
	for i, p := range l.Projects {
		out.Projects[i] = ServerProject(p)
	}
	return out
}

// ProjectServerLinks returns a project's links as its server_links: empty,
// never nil, for a project with none.
func ProjectServerLinks(links []sdkserver.LinkRef) []api.ProjectServerLink {
	out := make([]api.ProjectServerLink, len(links))
	for i, l := range links {
		out[i] = projectServerLink(l.ProjectLink, l.Active)
	}
	return out
}

func projectServerLink(l sdkserver.ProjectLink, active bool) api.ProjectServerLink {
	return api.ProjectServerLink{
		ID:                l.ID.String(),
		ServerURL:         l.ServerURL,
		ServerProjectID:   l.ServerProjectID,
		ServerProjectName: l.ServerProjectName,
		Status:            l.Status,
		Active:            active,
	}
}

// ServerLink returns d as one entry of GET /projects/{id}/server-links.
func ServerLink(d sdkserver.LinkDetails) api.ServerLink {
	out := api.ServerLink{
		ProjectServerLink: projectServerLink(d.Link, d.Active),
		StatusAt:          d.Link.StatusAt,
		SyncedAt:          d.Link.SyncedAt,
		LatestVersionID:   d.Link.LatestVersionID,
		ServerVersions:    d.ServerVersions,
	}
	if p := d.ServerProject; p != nil {
		role := string(p.Role)
		out.Owners, out.Role = ServerSubjects(p.Owners), &role
	}
	if ps := d.Sync; ps != nil {
		out.Sync = &api.ServerLinkSync{
			State:                string(ps.State),
			Unpushed:             ps.Unpushed,
			Missing:              len(ps.Missing),
			TagsNotInSync:        len(ps.Tags),
			TagsDiverged:         ps.TagsDiverged,
			PublicationsToSend:   ps.PublicationsToSend,
			PublicationsToRemove: ps.PublicationsToRemove,
		}
	}
	return out
}

// ServerLinkList returns links as the body of GET
// /projects/{id}/server-links.
func ServerLinkList(links []sdkserver.LinkDetails) api.ServerLinkList {
	out := api.ServerLinkList{ServerLinks: make([]api.ServerLink, len(links))}
	for i, d := range links {
		out.ServerLinks[i] = ServerLink(d)
	}
	return out
}
