package serverapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// headerRoundTripper shows that the client sends every request through the
// *http.Client it is given.
type headerRoundTripper struct {
	next http.RoundTripper
}

func (h headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer test-token")
	return h.next.RoundTrip(req)
}

func newClient(t *testing.T, baseURL string) *serverapi.ClientWithResponses {
	t.Helper()
	httpClient := &http.Client{Transport: headerRoundTripper{next: http.DefaultTransport}}
	c, err := serverapi.NewClientWithResponses(baseURL, serverapi.WithHTTPClient(httpClient))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestUnsetOperationIsNotImplemented(t *testing.T) {
	srv := apitest.NewServer(t, &apitest.Stub{})
	resp, err := newClient(t, srv.URL+apitest.BasePath).GetCurrentUserWithResponse(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != http.StatusNotImplemented || resp.JSONDefault == nil {
		t.Fatalf("status %d, body %s", resp.StatusCode(), resp.Body)
	}
	if got := resp.JSONDefault.Error.Code; got != serverapi.ErrorCodeNotImplemented {
		t.Errorf("code = %q, want not_implemented", got)
	}
	if resp.JSONDefault.Error.Details == nil {
		t.Error("details is missing")
	}
}

func TestClientCallsStubUnderBasePath(t *testing.T) {
	pushedAt := time.Date(2026, 12, 11, 10, 0, 0, 123456000, time.UTC)
	var gotAuth string
	var gotParams apigen.ListProjectsParams
	stub := &apitest.Stub{
		ListProjectsFunc: func(_ context.Context, req apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
			gotParams = req.Params
			owner := apigen.UserRef{ID: "5f1c0f8e-7a43-4b55-9a51-1d3c1b2b0a01", Username: "alice"}
			return apigen.ListProjects200JSONResponse{
				Projects: []apigen.Project{{
					ID:            "0b6e5d8a-0f5c-4c55-8d0e-3c6f7e2a9b10",
					Name:          "data-science",
					Owners:        []apigen.Subject{{Kind: apigen.SubjectKindUser, ID: owner.ID, Name: owner.Username}},
					Role:          apigen.RoleOwner,
					LatestVersion: apigen.VersionRef{ID: "abc123", PushedBy: owner, PushedAt: pushedAt},
					VersionCount:  1,
					CreatedAt:     pushedAt,
				}},
				NextCursor: "",
			}, nil
		},
	}
	// A server behind a base path: the client is given the whole prefix.
	const prefix = "/team/nebi" + apitest.BasePath
	inner := stub.Handler(prefix)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	limit, cursor := 2, "next"
	resp, err := newClient(t, srv.URL+prefix).ListProjectsWithResponse(context.Background(),
		&serverapi.ListProjectsParams{Limit: &limit, Cursor: &cursor})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != http.StatusOK || resp.JSON200 == nil {
		t.Fatalf("status %d, body %s", resp.StatusCode(), resp.Body)
	}
	if gotAuth != "Bearer test-token" {
		t.Errorf("Authorization = %q: the custom *http.Client was not used", gotAuth)
	}
	if gotParams.Limit == nil || *gotParams.Limit != 2 || gotParams.Cursor == nil || *gotParams.Cursor != "next" {
		t.Errorf("params = %+v", gotParams)
	}
	p := resp.JSON200.Projects[0]
	if p.Name != "data-science" || p.Role != serverapi.RoleOwner || p.Owners[0].Name != "alice" || p.Owners[0].Kind != serverapi.SubjectKindUser {
		t.Errorf("project = %+v", p)
	}
	if !p.LatestVersion.PushedAt.Equal(pushedAt) {
		t.Errorf("pushed_at = %v, want %v with microseconds", p.LatestVersion.PushedAt, pushedAt)
	}
}

func TestStubRefusals(t *testing.T) {
	stub := &apitest.Stub{
		GetProjectFunc: func(context.Context, apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
			return apigen.GetProject404JSONResponse{
				NotFoundJSONResponse: apigen.NotFoundJSONResponse(apitest.Error(apigen.ErrorCodeNotFound, "no project has that ID", nil)),
			}, nil
		},
	}
	c := newClient(t, apitest.NewServer(t, stub).URL+apitest.BasePath)

	got, err := c.GetProjectWithResponse(context.Background(), "0b6e5d8a-0f5c-4c55-8d0e-3c6f7e2a9b10")
	if err != nil {
		t.Fatal(err)
	}
	if got.StatusCode() != http.StatusNotFound || got.JSON404 == nil || got.JSON404.Error.Code != serverapi.ErrorCodeNotFound {
		t.Fatalf("status %d, body %s", got.StatusCode(), got.Body)
	}

	// A parameter the generated server cannot bind is a 422 in the error shape.
	resp, err := c.ListProjects(context.Background(), nil, func(_ context.Context, req *http.Request) error {
		req.URL.RawQuery = "limit=many"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := serverapi.ParseListProjectsResponse(resp)
	if err != nil {
		t.Fatal(err)
	}
	if list.StatusCode() != http.StatusUnprocessableEntity || list.JSON422 == nil ||
		list.JSON422.Error.Code != serverapi.ErrorCodeInvalidParameter || list.JSON422.Error.Details["parameter"] != "limit" {
		t.Fatalf("status %d, body %s", list.StatusCode(), list.Body)
	}
}
