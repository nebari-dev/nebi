package cli

import (
	"context"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The access actions of service: each one is a call to the server SDK in
// this process, converted to the client API's types as the server
// converts it. The CLI names a server project by its ID: the routes of a
// local project are for the UI.

func (s *service) ListServerAccess(ctx context.Context, serverProjectID string) (api.ServerAccess, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerAccess{}, err
	}

	a, err := conn.ListAccess(ctx, sdkserver.AccessTarget{ServerProjectID: serverProjectID})
	if err != nil {
		return api.ServerAccess{}, err
	}

	return apiconv.ServerAccess(a), nil
}

func (s *service) SetServerAccess(ctx context.Context, serverProjectID, kind, subjectID, role string) (api.ServerAccessWrite, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerAccessWrite{}, err
	}

	w, err := conn.SetAccess(ctx, sdkserver.AccessTarget{ServerProjectID: serverProjectID},
		sdkserver.SubjectKind(kind), subjectID, sdkserver.Role(role))
	if err != nil {
		return api.ServerAccessWrite{}, err
	}

	return apiconv.ServerAccessWrite(w, true), nil
}

func (s *service) RemoveServerAccess(ctx context.Context, serverProjectID, kind, subjectID string) (api.ServerAccessWrite, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerAccessWrite{}, err
	}

	w, err := conn.RemoveAccess(ctx, sdkserver.AccessTarget{ServerProjectID: serverProjectID}, sdkserver.SubjectKind(kind), subjectID)
	if err != nil {
		return api.ServerAccessWrite{}, err
	}

	return apiconv.ServerAccessWrite(w, false), nil
}

func (s *service) SearchServerUsers(ctx context.Context, req sdkserver.SearchRequest) (api.ServerUserList, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerUserList{}, err
	}

	page, err := conn.SearchUsers(ctx, req)
	if err != nil {
		return api.ServerUserList{}, err
	}

	return apiconv.ServerUserList(page), nil
}

func (s *service) SearchServerGroups(ctx context.Context, req sdkserver.SearchRequest) (api.ServerGroupList, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerGroupList{}, err
	}

	page, err := conn.SearchGroups(ctx, req)
	if err != nil {
		return api.ServerGroupList{}, err
	}

	return apiconv.ServerGroupList(page), nil
}
