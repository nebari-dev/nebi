package api

import (
	"fmt"
	"net/http"
	"reflect"
	"sort"

	"github.com/nebari-dev/nebi/internal/server/core"
)

// What the tests in api_test see of the package's insides.

// ChainNames are the names of the middleware, outermost first.
func (s *Server) ChainNames() []string {
	var names []string
	for _, m := range s.chain() {
		names = append(names, m.name)
	}
	return names
}

// tokens is the token sign-in of the server's authenticator.
func (s *Server) tokens() *tokenSignIn {
	switch a := s.auth.(type) {
	case *oidcAuth:
		return &a.tokenSignIn
	case *dummyAuth:
		return &a.tokenSignIn
	}
	panic("the server's authenticator has no token cache")
}

// AppliedClaims counts the tokens whose claims the server applied.
func (s *Server) AppliedClaims() int64 {
	return s.tokens().applied.Load()
}

// TokenCacheDump is everything the token cache holds, printed.
func (s *Server) TokenCacheDump() string {
	a := s.tokens()
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	return fmt.Sprintf("%#v %v", a.cache.entries, a.cache.entries)
}

// TokenCacheLen is the number of tokens in the cache.
func (s *Server) TokenCacheLen() int {
	a := s.tokens()
	a.cache.mu.Lock()
	defer a.cache.mu.Unlock()
	return len(a.cache.entries)
}

// Authenticate runs the server's authenticator on r.
func (s *Server) Authenticate(r *http.Request) (core.Caller, error) {
	return s.auth.authenticate(r)
}

// NotBuiltOperations are the Go names of the operations notBuilt answers,
// such as "ListProjects", sorted.
func NotBuiltOperations() []string {
	t := reflect.TypeFor[notBuilt]()
	names := make([]string, t.NumMethod())
	for i := range names {
		names[i] = t.Method(i).Name
	}
	sort.Strings(names)
	return names
}
