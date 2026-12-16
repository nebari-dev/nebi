package cli

import (
	"context"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The access actions of ownerAPI: each one is a call to the owner's client
// API, which runs the SDK there and holds the connection.

func (o *ownerAPI) ListServerAccess(ctx context.Context, serverProjectID string) (api.ServerAccess, error) {
	return o.c.ListServerAccess(ctx, serverProjectID)
}

func (o *ownerAPI) SetServerAccess(ctx context.Context, serverProjectID, kind, subjectID, role string) (api.ServerAccessWrite, error) {
	return o.c.SetServerAccess(ctx, serverProjectID, kind, subjectID, role)
}

func (o *ownerAPI) RemoveServerAccess(ctx context.Context, serverProjectID, kind, subjectID string) (api.ServerAccessWrite, error) {
	return o.c.RemoveServerAccess(ctx, serverProjectID, kind, subjectID)
}

func (o *ownerAPI) SearchServerUsers(ctx context.Context, req sdkserver.SearchRequest) (api.ServerUserList, error) {
	return o.c.SearchServerUsers(ctx, req)
}

func (o *ownerAPI) SearchServerGroups(ctx context.Context, req sdkserver.SearchRequest) (api.ServerGroupList, error) {
	return o.c.SearchServerGroups(ctx, req)
}
