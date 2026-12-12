package api

import (
	"bytes"
	"context"
	"net/http"
	"runtime"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// errDatabaseUnavailable is GET /health's refusal.
func errDatabaseUnavailable(cause error) *apiError {
	return &apiError{
		status: http.StatusServiceUnavailable, code: apigen.ErrorCodeDatabaseUnavailable,
		message: "the database does not answer", cause: cause,
	}
}

// GetHealth answers 200 when the database answers, and 503
// database_unavailable otherwise.
func (h *handlers) GetHealth(ctx context.Context, _ apigen.GetHealthRequestObject) (apigen.GetHealthResponseObject, error) {
	if err := h.core.Ping(ctx); err != nil {
		return nil, errDatabaseUnavailable(err)
	}
	return apigen.GetHealth200JSONResponse{Status: apigen.HealthStatusOk}, nil
}

// GetServerVersion returns the build and the API version.
func (h *handlers) GetServerVersion(context.Context, apigen.GetServerVersionRequestObject) (apigen.GetServerVersionResponseObject, error) {
	version := h.build.Version
	if version == "" {
		version = "dev"
	}
	return apigen.GetServerVersion200JSONResponse{
		Version:    version,
		Commit:     h.build.Commit,
		GoVersion:  runtime.Version(),
		Os:         runtime.GOOS,
		Arch:       runtime.GOARCH,
		APIVersion: ServerAPIVersion,
	}, nil
}

// GetOpenAPISpec returns openapi.yaml as it is embedded: the spec the
// handlers were generated from.
func (h *handlers) GetOpenAPISpec(context.Context, apigen.GetOpenAPISpecRequestObject) (apigen.GetOpenAPISpecResponseObject, error) {
	return apigen.GetOpenAPISpec200ApplicationYamlResponse{
		Body:          bytes.NewReader(OpenAPISpec),
		ContentLength: int64(len(OpenAPISpec)),
	}, nil
}
