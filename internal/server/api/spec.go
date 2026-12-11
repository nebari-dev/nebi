// Package api is the HTTP side of the nebi team server
// (https://github.com/nebari-dev/nebi/issues/737). Its contract is
// openapi.yaml, from which the handler interface in apigen and the client in
// internal/client/sdk/server/serverapi are generated.
package api

import _ "embed"

// OpenAPISpec is openapi.yaml, the spec the handler interface in apigen was
// generated from.
//
//go:embed openapi.yaml
var OpenAPISpec []byte
