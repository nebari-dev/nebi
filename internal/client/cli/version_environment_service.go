package cli

import (
	"context"
	"io"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The version environment actions of service: each one reads the
// version's files with the server SDK and builds what the client API would
// return, with the same apiconv functions.

// versionFiles reads the files of the version ref names, here or from the
// copy of the server's line.
func (s *service) versionFiles(ctx context.Context, projectID uuid.UUID, ref string) (*sdkserver.VersionFiles, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return nil, err
	}

	return conn.GetVersionFiles(ctx, projectID, ref)
}

func (s *service) GetVersionSpec(ctx context.Context, projectID uuid.UUID, ref string) (api.VersionSpec, error) {
	f, err := s.versionFiles(ctx, projectID, ref)
	if err != nil {
		return api.VersionSpec{}, err
	}

	return apiconv.VersionSpec(f)
}

func (s *service) GetVersionPackages(ctx context.Context, projectID uuid.UUID, ref, platform string) (api.VersionPackages, error) {
	f, err := s.versionFiles(ctx, projectID, ref)
	if err != nil {
		return api.VersionPackages{}, err
	}

	return apiconv.VersionPackages(f, platform)
}

func (s *service) WriteVersionArchive(ctx context.Context, projectID uuid.UUID, ref string, w io.Writer) (versionArchive, error) {
	f, err := s.versionFiles(ctx, projectID, ref)
	if err != nil {
		return versionArchive{}, err
	}

	if err := artifact.WriteArchive(w, f.Manifest, f.Lock, f.CreatedAt); err != nil {
		return versionArchive{}, err
	}

	return versionArchive{Name: apiconv.VersionArchiveName(f), VersionID: f.VersionID}, nil
}
