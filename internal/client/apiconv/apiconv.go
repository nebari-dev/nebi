// Package apiconv converts what the client SDK and the job runner return
// into the client API's types (internal/client/api).
//
// The server writes these types as its responses. The CLI prints the same
// types when it runs the SDK itself, so a command's output does not depend
// on which process ran it. The package therefore imports neither the
// server nor anything the server is served with.
package apiconv

import (
	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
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

// ProjectSummary returns p as one project of the API's projects list.
func ProjectSummary(p local.ProjectSummary) api.ProjectSummary {
	remotes := make([]api.RemoteRef, len(p.Remotes))
	for i, r := range p.Remotes {
		remotes[i] = api.RemoteRef{ServerURL: r.ServerURL, RemoteProjectID: r.RemoteProjectID}
	}

	return api.ProjectSummary{
		ID:                     p.ID.String(),
		Name:                   p.Name,
		Path:                   p.Path,
		State:                  string(p.State),
		JobID:                  nullableID(p.JobID),
		InstalledVersionID:     p.InstalledVersion,
		LastInstalledVersionID: p.LastInstalledVersion,
		LatestVersionID:        p.LatestVersion,
		SizeBytes:              p.SizeBytes,
		Remotes:                remotes,
		CreatedAt:              p.CreatedAt,
	}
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
