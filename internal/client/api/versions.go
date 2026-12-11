package api

import "time"

// Version is one version of a project: the body of GET
// /projects/{id}/versions/{version}. The pixi.toml and pixi.lock it holds
// are not part of it.
type Version struct {
	// ID is the version's identity on every machine: its hash, 64
	// lowercase hex characters. Output shows its first 7 characters.
	ID        string `json:"id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	ProjectID string `json:"project_id" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	// BaseVersionID is the version this one was created from. Null only
	// for the first version of a project.
	BaseVersionID *string `json:"base_version_id" example:"4b1d0c6e9a8f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4"`
	// ContentHash is the hash of the version's pixi.toml and pixi.lock: two
	// versions with the same content hash are the same environment.
	ContentHash string `json:"content_hash" example:"sha-3a7bd3e2360a"`
	// Origin is how the version entered this machine's history.
	Origin      string `json:"origin" enums:"created,resolved,pulled,registry" example:"created"`
	Author      string `json:"author" example:"me"`
	Description string `json:"description" example:"Pinned numpy"`
	// Tags are the version's tags, with latest first on the newest version
	// and the others by name.
	Tags []string `json:"tags" example:"latest,v1"`
	// Installed reports whether the version is the one installed in the
	// project directory.
	Installed bool      `json:"installed" example:"false"`
	CreatedAt time.Time `json:"created_at" example:"2026-11-30T10:00:00Z"`
}
