package apiconv

import (
	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// ProjectSync returns ps as the body of GET /projects/{id}/sync.
func ProjectSync(ps *sdkserver.ProjectSync) api.ProjectSync {
	out := api.ProjectSync{
		State:                string(ps.State),
		Unpushed:             ps.Unpushed,
		Missing:              MissingVersions(ps.Missing),
		Tags:                 TagSyncs(ps.Tags),
		TagsDiverged:         ps.TagsDiverged,
		PublicationsToSend:   ps.PublicationsToSend,
		PublicationsToRemove: ps.PublicationsToRemove,
	}
	if l := ps.Link; l != nil {
		out.Link = &api.SyncLink{
			ID: l.ID.String(), ServerURL: l.ServerURL, ServerProjectID: l.ServerProjectID,
			ServerProjectName: l.ServerProjectName, LatestVersionID: l.LatestVersionID,
			SyncedAt: l.SyncedAt, Status: l.Status, StatusAt: l.StatusAt,
		}
	}
	return out
}

// MissingVersions returns list as the API's missing versions. Never nil.
func MissingVersions(list []sdkserver.MissingVersion) []api.MissingVersion {
	out := make([]api.MissingVersion, len(list))
	for i, m := range list {
		out[i] = api.MissingVersion{
			ID: m.ID, BaseVersionID: m.BaseVersionID, ContentHash: m.ContentHash,
			Author: m.Author, Description: m.Description, CreatedAt: m.CreatedAt,
			PushedBy: m.PushedBy, PushedByID: m.PushedByID, PushedAt: m.PushedAt,
			Added: nonNilStrings(m.Added), Removed: nonNilStrings(m.Removed), Changed: nonNilStrings(m.Changed),
		}
	}
	return out
}

// TagSyncs returns list as the API's tag states. Never nil.
func TagSyncs(list []sdkserver.TagSync) []api.TagSync {
	out := make([]api.TagSync, len(list))
	for i, t := range list {
		out[i] = api.TagSync{Name: t.Name, State: string(t.State), VersionID: t.VersionID, ServerVersionID: t.ServerVersionID}
	}
	return out
}

// TagsSeen returns the tags of a push or pull request as the server SDK
// takes them.
func TagsSeen(list []api.TagSeen) []sdkserver.TagSeen {
	if len(list) == 0 {
		return nil
	}
	out := make([]sdkserver.TagSeen, len(list))
	for i, t := range list {
		out[i] = sdkserver.TagSeen{Name: t.Name, VersionID: t.VersionID, ServerVersionID: t.ServerVersionID}
	}
	return out
}

// PushCheck returns c as the body of POST /projects/{id}/push/check.
func PushCheck(c *sdkserver.PushCheck) api.PushCheck {
	return api.PushCheck{
		CreatesProject:     c.CreatesProject,
		Versions:           nonNilStrings(c.Versions),
		TagChanges:         TagSyncs(c.TagChanges),
		TagConflicts:       TagSyncs(c.TagConflicts),
		PublicationChanges: c.PublicationChanges,
		Missing:            MissingVersions(c.Missing),
	}
}

// VersionSync returns one row of a project's version list, with its sync
// state, as the API's version. A version that is on the server only has
// no origin and no tags here, and is not installed; projectID is its
// project.
func VersionSync(projectID uuid.UUID, row *sdkserver.VersionSync) api.Version {
	var out api.Version
	if row.Version != nil {
		out = Version(row.Version)
	} else {
		sv := row.Server
		out = api.Version{
			ID: sv.ID, ProjectID: projectID.String(), BaseVersionID: sv.BaseVersionID, ContentHash: sv.ContentHash,
			Author: sv.Author, Description: sv.Description, Tags: []string{}, CreatedAt: sv.CreatedAt,
		}
	}
	out.SyncState = string(row.State)
	out.NewestOnServer = row.NewestOnServer
	out.ServerTags = nonNilStrings(row.ServerTags)
	out.ServerPublications = make([]api.ServerPublication, len(row.ServerPublications))
	for i, p := range row.ServerPublications {
		out.ServerPublications[i] = api.ServerPublication{
			Host: p.Host, Repository: p.Repository, Tag: p.Tag, VersionID: p.VersionID, Digest: p.Digest,
			ReportedBy: p.ReportedBy, ReportedAt: p.ReportedAt,
		}
	}
	if sv := row.Server; sv != nil {
		at := sv.PushedAt
		out.PushedBy, out.PushedByID, out.PushedAt = sv.PushedBy, sv.PushedByID, &at
	}
	return out
}

// VersionSyncList returns rows as the body of GET /projects/{id}/versions.
func VersionSyncList(projectID uuid.UUID, rows []sdkserver.VersionSync) api.VersionList {
	out := api.VersionList{Versions: make([]api.Version, len(rows))}
	for i := range rows {
		out.Versions[i] = VersionSync(projectID, &rows[i])
	}
	return out
}
