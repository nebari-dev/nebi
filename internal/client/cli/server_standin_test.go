package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// standInClientID is the client ID the stand-in's identity provider issues
// tokens for.
const standInClientID = "nebi"

var alice = authtest.Identity{Subject: "sub-alice", Username: "alice", Email: "alice@example.com", EmailVerified: true}

// standIn is a nebi server built from the generated server interface
// (apitest), with the reworked server's authentication in front: with type
// oidc it accepts the access tokens its identity provider signed.
type standIn struct {
	srv      *httptest.Server
	idp      *authtest.Server
	verifier *oidc.IDTokenVerifier
	// refuse makes it answer 401 to every request but auth/config, as a
	// server does once a token has expired or been revoked.
	refuse atomic.Bool
	// fail makes it answer 500 internal_error to every request but
	// auth/config.
	fail atomic.Bool
	// requests counts the requests it got.
	requests atomic.Int64
	// signedIn counts the auth/me requests it answered for a user, as it
	// does for the token of an approved sign-in before the client stores
	// the connection.
	signedIn atomic.Int64
}

func newStandIn(t *testing.T, auth apigen.AuthType) *standIn {
	t.Helper()
	si := &standIn{}
	if auth == apigen.AuthTypeOIDC {
		idp, err := authtest.NewServer(standInClientID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(idp.Close)
		si.idp = idp
		provider, err := oidc.NewProvider(context.Background(), idp.URL)
		if err != nil {
			t.Fatal(err)
		}
		si.verifier = provider.Verifier(&oidc.Config{ClientID: standInClientID})
	}
	type identityKey struct{}
	stub := &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			cfg := apigen.GetAuthConfig200JSONResponse{Type: auth}
			if si.idp != nil {
				cfg.IssuerURL, cfg.ClientID, cfg.Scopes = si.idp.URL, standInClientID, []string{"openid", "profile", "email"}
			}
			return cfg, nil
		},
		GetCurrentUserFunc: func(ctx context.Context, _ apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error) {
			if id, ok := ctx.Value(identityKey{}).(authtest.Identity); ok {
				si.signedIn.Add(1)
				return apigen.GetCurrentUser200JSONResponse{ID: "5f1c0f8e-7a43-4b55-9a51-1d3c1b2b0a01", Username: id.Username, Email: id.Email}, nil
			}
			return apigen.GetCurrentUser401JSONResponse{UnauthorizedJSONResponse: apigen.UnauthorizedJSONResponse{Body: apitest.Error(apigen.ErrorCodeUnauthorized, "no caller", nil), Headers: apigen.UnauthorizedResponseHeaders{WWWAuthenticate: "Bearer"}}}, nil
		},
	}
	inner := stub.Handler(apitest.BasePath)
	si.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		si.requests.Add(1)
		if !strings.HasSuffix(r.URL.Path, "/auth/config") {
			switch {
			case si.fail.Load():
				apitest.WriteError(w, http.StatusInternalServerError, apigen.ErrorCodeInternalError, "boom", nil)
				return
			case si.refuse.Load():
				apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "the token is not valid", nil)
				return
			case auth == apigen.AuthTypeOIDC:
				id, ok := si.authenticate(r)
				if !ok {
					apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "the token is not valid", nil)
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
			case auth == apigen.AuthTypeDummy:
				user, groups, ok := apitest.DummyCaller(r)
				if !ok {
					apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "the token has no user claim", nil)
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), identityKey{}, authtest.Identity{Username: user, Groups: groups}))
			}
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(si.srv.Close)
	return si
}

// URL is the stand-in's base URL.
func (si *standIn) URL() string { return si.srv.URL }

// host is its host:port.
func (si *standIn) host() string { return strings.TrimPrefix(si.srv.URL, "http://") }

func (si *standIn) authenticate(r *http.Request) (authtest.Identity, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return authtest.Identity{}, false
	}
	idToken, err := si.verifier.Verify(r.Context(), token)
	if err != nil {
		return authtest.Identity{}, false
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return authtest.Identity{}, false
	}
	return authtest.Identity{Subject: idToken.Subject, Username: claims.Username, Email: claims.Email}, true
}

// closedURL is the URL of a server that is not there.
func closedURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}
