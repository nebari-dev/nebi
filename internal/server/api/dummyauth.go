package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nebari-dev/nebi/internal/server/core"
)

// DummyIssuer is the issuer of every identity a dummy server makes. It is
// not a URL, so it never equals an auth.oidc_issuer_url, and the users of
// a dummy server are never the users of an identity provider.
const DummyIssuer = "dummy"

// dummyAuth is the authenticator of auth.type dummy, for development and
// testing (https://github.com/nebari-dev/nebi/issues/744). A request
// carries a JWT, and the caller is the user its user claim names. Nothing
// in the token is verified: not the signature, the algorithm, the issuer,
// the audience or the expiry. It uses the token cache of oidcAuth, so a
// token seen in the last five minutes is not applied again, unless the
// user's groups have changed since, as another token of the user was
// applied: then it is applied again, so that its own groups count.
type dummyAuth struct {
	tokenSignIn
}

func newDummyAuth(svc *core.Service, now func() time.Time, logger *slog.Logger) *dummyAuth {
	return &dummyAuth{tokenSignIn: newTokenSignIn(svc, now, logger)}
}

func (a *dummyAuth) authenticate(r *http.Request) (core.Caller, error) {
	raw, err := bearerToken(r.Header.Get("Authorization"))
	if err != nil {
		a.logger.Debug("request not authenticated", "reason", err)
		return core.Caller{}, errUnauthorized
	}
	// The claims are read on every request, the token cache's hits too:
	// reading them costs nothing, as nothing is verified.
	claims, err := DummyClaims(raw)
	if err != nil {
		a.logger.Debug("request not authenticated", "reason", err)
		return core.Caller{}, errUnauthorized
	}
	c, err := a.caller(r.Context(), raw, func(context.Context) (core.Claims, time.Time, error) {
		return claims, time.Time{}, nil
	})
	if err != nil {
		return core.Caller{}, err
	}
	// A token the cache knows is answered with the user's group rows as
	// they are now, which a later token of the same user may have
	// rewritten. Its own groups are in it, so when they differ it is
	// applied again: a request runs with the groups its token names
	// (https://github.com/nebari-dev/nebi/issues/744, assumption 14), and
	// a token with no groups claim is never an admin. An oidc server keeps
	// the rows, as reading a token's claims there means verifying it.
	if slices.Equal(c.Groups, core.NormalizeGroups(claims.Groups)) {
		return c, nil
	}
	return a.signIn(context.WithoutCancel(r.Context()), claims, time.Time{}, sha256.Sum256([]byte(raw)))
}

// start has nothing to run. Server.Start warns that the server believes
// any token.
func (a *dummyAuth) start(context.Context) {}

// DummyClaims reads a dummy token: three base64url parts separated by
// dots, of which the third may be empty. The first part is not read. The
// second must decode to a JSON object with a user claim that is a string,
// not blank after trimming and at most core.MaxSubjectBytes once trimmed
// and lowercased. That value is the subject and the username, under
// DummyIssuer. The groups and email claims are read when present; the
// email counts as verified, as nothing in the token is verified anyway.
func DummyClaims(raw string) (core.Claims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return core.Claims{}, fmt.Errorf("the token has %d parts, not 3", len(parts))
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return core.Claims{}, fmt.Errorf("the token's payload is not base64url: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(payload, &fields); err != nil || fields == nil {
		return core.Claims{}, errors.New("the token's payload is not a JSON object")
	}
	var user string
	if v, ok := fields["user"]; !ok {
		return core.Claims{}, errors.New("the token has no user claim")
	} else if err := json.Unmarshal(v, &user); err != nil || string(v) == "null" {
		return core.Claims{}, errors.New("the token's user claim is not a string")
	}
	user = strings.ToLower(strings.TrimSpace(user))
	if user == "" {
		return core.Claims{}, errors.New("the token's user claim is blank")
	}
	if len(user) > core.MaxSubjectBytes {
		return core.Claims{}, fmt.Errorf("the token's user claim is longer than %d bytes", core.MaxSubjectBytes)
	}
	claims := core.Claims{Issuer: DummyIssuer, Subject: user, PreferredUsername: user}
	if v, ok := fields["groups"]; ok {
		if err := json.Unmarshal(v, &claims.Groups); err != nil {
			return core.Claims{}, errors.New("the token's groups claim is not a list of strings")
		}
	}
	if v, ok := fields["email"]; ok {
		if err := json.Unmarshal(v, &claims.Email); err != nil {
			return core.Claims{}, errors.New("the token's email claim is not a string")
		}
		claims.EmailVerified = claims.Email != ""
	}
	return claims, nil
}

// DummyToken makes the token a client sends to a dummy server for the user
// in the groups: an unsigned JWT, whose header is {"alg":"none"} and whose
// third part is empty. The token is no secret.
func DummyToken(user string, groups []string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims := struct {
		User   string   `json:"user"`
		Groups []string `json:"groups,omitempty"`
	}{User: user, Groups: groups}
	payload, _ := json.Marshal(claims) // a string and strings always marshal
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
}
