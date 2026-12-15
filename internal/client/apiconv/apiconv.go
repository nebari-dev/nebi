// Package apiconv converts what the client SDK and the job runner return
// into the client API's types (internal/client/api).
//
// The server writes these types as its responses. The CLI prints the same
// types when it runs the SDK itself, so a command's output does not depend
// on which process ran it. The package therefore imports neither the
// server nor anything the server is served with.
package apiconv

import (
	"encoding/json"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// Job returns j as the API's job, with the name of its project.
func Job(j jobs.Job, projectName string) api.Job {
	out := api.Job{
		ID: j.ID.String(), ProjectID: j.ProjectID.String(), ProjectName: projectName,
		Type: string(j.Type), Status: string(j.Status), Stage: j.Stage, Error: j.Error,
		CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
	}
	if j.VersionID != nil {
		out.VersionID = *j.VersionID
	}
	if j.Status == jobs.StatusFailed {
		out.ErrorCode = j.ErrorCode
		if len(j.ErrorDetails) > 0 {
			// Details the runner encoded from a map decode into one.
			_ = json.Unmarshal(j.ErrorDetails, &out.ErrorDetails)
		}
	}
	if len(j.Result) > 0 {
		out.Result = j.Result
	}
	return out
}

// Project returns p as the API's project record.
func Project(p *local.Project) api.Project {
	return api.Project{
		ID:                     p.ID.String(),
		Name:                   p.Name,
		Path:                   p.Path,
		InstalledVersionID:     p.InstalledVersionID,
		LastInstalledVersionID: p.LastInstalledVersionID,
		CreatedAt:              p.CreatedAt,
	}
}

// ProjectSummary returns p as one project of the API's projects list, with
// no server links: sdk/local does not know them. The caller sets
// ServerLinks with ProjectServerLinks.
func ProjectSummary(p local.ProjectSummary) api.ProjectSummary {
	return api.ProjectSummary{
		ID:                     p.ID.String(),
		Name:                   p.Name,
		Path:                   p.Path,
		State:                  string(p.State),
		JobID:                  nullableID(p.JobID),
		InstalledVersionID:     p.InstalledVersionID,
		LastInstalledVersionID: p.LastInstalledVersionID,
		LatestVersionID:        p.LatestVersionID,
		InstalledVersion:       versionBrief(p.InstalledVersion),
		LatestVersion:          versionBrief(p.LatestVersion),
		OfferInstallLatest:     p.OfferInstallLatest,
		SizeBytes:              p.SizeBytes,
		ServerLinks:            []api.ProjectServerLink{},
		CreatedAt:              p.CreatedAt,
		SyncState:              string(sdkserver.StateNotLinked),
	}
}

// versionBrief returns v as the API's version brief, or nil when v is nil.
func versionBrief(v *local.VersionBrief) *api.VersionBrief {
	if v == nil {
		return nil
	}
	tags := v.Tags
	if tags == nil {
		tags = []string{}
	}
	return &api.VersionBrief{ID: v.ID, Description: v.Description, Tags: tags, CreatedAt: v.CreatedAt}
}

// ProjectDetail returns p as the API's project detail.
func ProjectDetail(p *local.ProjectDetail) api.ProjectDetail {
	return api.ProjectDetail{
		ProjectSummary: ProjectSummary(p.ProjectSummary),
		VersionCount:   p.VersionCount,
	}
}

func nullableID(uid *uuid.UUID) *string {
	if uid == nil {
		return nil
	}

	s := uid.String()

	return &s
}

// Registry returns r as the API's registry. Every registry the API and
// the CLI print goes through it, so a field added to the API's registry is
// set here, once. The secret is not in r and never in the result.
func Registry(r registry.RegistrySummary) api.Registry {
	return api.Registry{
		ID:        r.ID.String(),
		Name:      r.Name,
		Host:      r.Host,
		PlainHTTP: r.PlainHTTP,
		Namespace: r.Namespace,
		Username:  r.Username,
		HasSecret: r.HasSecret,
		Unpublish: string(r.Unpublish),
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

// RegistryList returns regs as the body of GET /registries, with the Kind
// of the secret store they are kept in.
func RegistryList(regs []registry.RegistrySummary, secretStore string) api.RegistryList {
	out := api.RegistryList{Registries: make([]api.Registry, len(regs)), SecretStore: secretStore}
	for i, r := range regs {
		out.Registries[i] = Registry(r)
	}
	return out
}

// PublishDefaults returns d as the body of GET
// /projects/{id}/versions/{ref}/publish-defaults.
func PublishDefaults(d *registry.PublishDefaults) api.PublishDefaults {
	out := api.PublishDefaults{VersionID: d.VersionID, Targets: make([]api.PublishTarget, len(d.Targets))}
	for i, t := range d.Targets {
		out.Targets[i] = api.PublishTarget{RegistryID: t.RegistryID.String(), Repository: t.Repository, Tag: t.Tag}
	}
	return out
}

// Publication returns p as the API's publication. Its project and times
// are not part of the API's type: a publication is read through its
// project.
func Publication(p registry.Publication) api.Publication {
	return api.Publication{
		ID:         p.ID.String(),
		VersionID:  p.VersionID,
		RegistryID: nullableID(p.RegistryID),
		Host:       p.Host,
		Repository: p.Repository,
		Tag:        p.Tag,
		Digest:     p.Digest,
		Status:     string(p.Status),
		ErrorCode:  p.ErrorCode,
		Error:      p.Error,
		JobID:      nullableID(p.JobID),
	}
}

// PublicationList returns pubs as the body of GET
// /projects/{id}/publications.
func PublicationList(pubs []registry.Publication) api.PublicationList {
	out := api.PublicationList{Publications: make([]api.Publication, len(pubs))}
	for i, p := range pubs {
		out.Publications[i] = Publication(p)
	}
	return out
}

// Version returns v as the body of GET /projects/{id}/versions/{version}.
func Version(v *local.ProjectVersionSummary) api.Version {
	tags := v.Tags
	if tags == nil {
		tags = []string{}
	}
	return api.Version{
		ID:            v.ID,
		ProjectID:     v.ProjectID.String(),
		BaseVersionID: v.BaseVersionID,
		ContentHash:   v.ContentHash,
		Origin:        string(v.Origin),
		Author:        v.Author,
		Description:   v.Description,
		Tags:          tags,
		Installed:     v.Installed,
		CreatedAt:     v.CreatedAt,

		ServerTags:         []string{},
		ServerPublications: []api.ServerPublication{},
	}
}

// VersionList returns list as the body of GET /projects/{id}/versions.
func VersionList(list []local.ProjectVersionSummary) api.VersionList {
	out := api.VersionList{Versions: make([]api.Version, len(list))}
	for i := range list {
		out.Versions[i] = Version(&list[i])
	}
	return out
}

// CreatedVersion returns res, what CreateVersion or CreateResolvedVersion
// returned, as the API's body. get reads a recorded version as GetVersion
// does, with its tags, so the body shows the version as the list will;
// when it fails, the version is shown without tags: it is recorded all
// the same. job converts the result's job with its project name.
func CreatedVersion(res *local.CreateVersionResult, get func(id string) (*local.ProjectVersionSummary, error), job func(jobs.Job) api.Job) api.CreatedVersion {
	out := api.CreatedVersion{InstallError: res.InstallError}
	if res.Version != nil {
		sum, err := get(res.Version.ID)
		if err != nil {
			sum = &local.ProjectVersionSummary{ProjectVersion: *res.Version}
		}
		v := Version(sum)
		out.Version = &v
	}
	if res.Job != nil {
		j := job(*res.Job)
		out.Job = &j
	}
	return out
}
