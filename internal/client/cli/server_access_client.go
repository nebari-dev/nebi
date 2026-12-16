package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// serverAccessPath is the path of the access to a server project, with
// the subject when kind is set. Each part is escaped: the owner answers an
// ID that is not one as not found, and a kind that is not one as
// invalid_parameter.
func serverAccessPath(serverProjectID, kind, subjectID string) string {
	path := "/server/projects/" + url.PathEscape(serverProjectID) + "/access"
	if kind != "" {
		path += "/" + url.PathEscape(kind) + "/" + url.PathEscape(subjectID)
	}

	return path
}

// ListServerAccess calls GET /server/projects/{id}/access.
func (c *Client) ListServerAccess(ctx context.Context, serverProjectID string) (api.ServerAccess, error) {
	var out api.ServerAccess
	_, err := c.doJSON(ctx, http.MethodGet, serverAccessPath(serverProjectID, "", ""), nil, &out)
	return out, err
}

// SetServerAccess calls PUT /server/projects/{id}/access/{kind}/{subject_id}.
func (c *Client) SetServerAccess(ctx context.Context, serverProjectID, kind, subjectID, role string) (api.ServerAccessWrite, error) {
	var out api.ServerAccessWrite
	_, err := c.doJSON(ctx, http.MethodPut, serverAccessPath(serverProjectID, kind, subjectID), api.SetServerAccessRequest{Role: role}, &out)
	return out, err
}

// RemoveServerAccess calls DELETE
// /server/projects/{id}/access/{kind}/{subject_id}.
func (c *Client) RemoveServerAccess(ctx context.Context, serverProjectID, kind, subjectID string) (api.ServerAccessWrite, error) {
	var out api.ServerAccessWrite
	_, err := c.doJSON(ctx, http.MethodDelete, serverAccessPath(serverProjectID, kind, subjectID), nil, &out)
	return out, err
}

// searchQuery is the query of a user or a group search.
func searchQuery(req sdkserver.SearchRequest) string {
	q := url.Values{}
	if req.Search != "" {
		q.Set("search", req.Search)
	}
	if req.Limit != 0 {
		q.Set("limit", strconv.Itoa(req.Limit))
	}
	if req.Cursor != "" {
		q.Set("cursor", req.Cursor)
	}
	if len(q) == 0 {
		return ""
	}

	return "?" + q.Encode()
}

// SearchServerUsers calls GET /server/users.
func (c *Client) SearchServerUsers(ctx context.Context, req sdkserver.SearchRequest) (api.ServerUserList, error) {
	var out api.ServerUserList
	_, err := c.doJSON(ctx, http.MethodGet, "/server/users"+searchQuery(req), nil, &out)
	return out, err
}

// SearchServerGroups calls GET /server/groups.
func (c *Client) SearchServerGroups(ctx context.Context, req sdkserver.SearchRequest) (api.ServerGroupList, error) {
	var out api.ServerGroupList
	_, err := c.doJSON(ctx, http.MethodGet, "/server/groups"+searchQuery(req), nil, &out)
	return out, err
}
