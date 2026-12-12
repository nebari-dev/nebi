package api

import (
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// handlers implements apigen.StrictServerInterface, the interface
// generated from openapi.yaml: one method per operation. A handler that
// does not match the spec does not build.
//
// Handlers are thin: a handler reads the request, calls one function of
// core and maps the result. It runs no query and checks no role. A
// refusal is an error it returns, which errorWriter.write maps (errors.go): it
// never writes an error response or picks a status itself. The caller of
// an operation that needs a token is callerFrom(ctx).
//
// Each operation is in a file of its own, or with its kind. An operation
// that is in the spec and not built yet is a method of notBuilt, embedded
// here, which answers 501 not_implemented (notbuilt.go).
type handlers struct {
	notBuilt

	core  *core.Service
	auth  AuthOptions
	build BuildInfo
}

var _ apigen.StrictServerInterface = (*handlers)(nil)
