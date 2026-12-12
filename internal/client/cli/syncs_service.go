package cli

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The sync actions of service: each one calls the server or project SDK in
// this process and returns what the client API would, with the same
// errors.

func (s *service) GetSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ProjectSync{}, err
	}

	ps, err := conn.GetSync(ctx, projectID)
	if err != nil {
		return api.ProjectSync{}, err
	}

	return apiconv.ProjectSync(ps), nil
}

func (s *service) RefreshSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ProjectSync{}, err
	}

	ps, err := conn.Refresh(ctx, projectID)
	if err != nil {
		return api.ProjectSync{}, err
	}

	return apiconv.ProjectSync(ps), nil
}

func pushRequest(projectID uuid.UUID, req api.PushRequest) sdkserver.PushRequest {
	return sdkserver.PushRequest{ProjectID: projectID, VersionID: req.VersionID, ServerName: req.ServerName,
		OverwriteTags: req.OverwriteTags, OverwriteTagsSeen: apiconv.TagsSeen(req.OverwriteTagsSeen)}
}

func (s *service) CheckPush(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.PushCheck, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.PushCheck{}, err
	}

	check, err := conn.CheckPush(ctx, pushRequest(projectID, req))
	if err != nil {
		return api.PushCheck{}, err
	}

	return apiconv.PushCheck(check), nil
}

func (s *service) Push(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.Job, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.Job{}, err
	}

	j, err := conn.Push(ctx, pushRequest(projectID, req))
	if err != nil {
		return api.Job{}, err
	}

	return s.withNames(ctx, *j)[0], nil
}

func (s *service) Pull(ctx context.Context, projectID uuid.UUID, req api.PullRequest) (api.Job, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.Job{}, err
	}

	j, err := conn.Pull(ctx, sdkserver.PullRequest{
		ProjectID: projectID, VersionID: req.VersionID, ResetTags: req.ResetTags, ResetTagsSeen: apiconv.TagsSeen(req.ResetTagsSeen),
	})
	if err != nil {
		return api.Job{}, err
	}

	return s.withNames(ctx, *j)[0], nil
}

func (s *service) Rebase(ctx context.Context, projectID uuid.UUID) (api.Job, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.Job{}, err
	}

	j, err := conn.Rebase(ctx, projectID)
	if err != nil {
		return api.Job{}, err
	}

	return s.withNames(ctx, *j)[0], nil
}

func (s *service) ResetToServer(ctx context.Context, projectID uuid.UUID, req api.ResetToServerRequest) (api.Job, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.Job{}, err
	}

	j, err := conn.ResetToServer(ctx, sdkserver.ResetToServerRequest{
		ProjectID: projectID, UnpushedVersionIDs: req.UnpushedVersionIDs, ForgetPublications: req.ForgetPublications,
	})
	if err != nil {
		return api.Job{}, err
	}

	return s.withNames(ctx, *j)[0], nil
}

// DeleteVersion resolves ref and deletes the version, as DELETE
// /projects/{id}/versions/{version} does.
func (s *service) DeleteVersion(ctx context.Context, projectID uuid.UUID, ref string, forgetPublications bool) error {
	v, err := s.sdk.ResolveVersion(ctx, projectID, ref)
	if err != nil {
		return s.versionHere(ctx, projectID, ref, err)
	}

	return s.sdk.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: projectID, VersionID: v.ID, ForgetPublications: forgetPublications})
}

// versionHere is the client API's versionHere: err, or, when err is
// local.ErrNotFound and ref names a version on the server only, the error
// that says so.
func (s *service) versionHere(ctx context.Context, projectID uuid.UUID, ref string, err error) error {
	if ref == "" || !errors.Is(err, local.ErrNotFound) {
		return err
	}

	conn, connErr := s.serverSDK()
	if connErr != nil {
		return err
	}

	if so := conn.CheckHere(ctx, projectID, ref); so != nil {
		return so
	}

	return err
}

// syncState is the project's sync state, as GET /projects and GET
// /projects/{id} carry it: unknown when it cannot be read, so one
// project's broken copy of the server's line fails neither the list nor
// the project; 'nebi status' says why. It returns local.ErrNotFound for a
// project deleted meanwhile.
func (s *service) syncState(ctx context.Context, projectID uuid.UUID) (string, error) {
	// An SDK that cannot be opened fails every project alike.
	conn, err := s.serverSDK()
	if err != nil {
		return "", err
	}

	state, err := conn.ProjectState(ctx, projectID)
	switch {
	case errors.Is(err, local.ErrNotFound):
		return "", err
	case err != nil:
		return api.StateUnknown, nil
	}

	return string(state), nil
}
