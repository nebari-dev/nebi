package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The handlers of the server connection
// (https://github.com/nebari-dev/nebi/issues/734). No request or response
// of these routes is logged: the router logs a failure with its method and
// path only, and the body of POST /server/connect carries a token. No
// response holds a token: apiconv.ServerConnection copies the fields of a
// connection one by one.

// errServerAnswered names the mapping of an *sdkserver.ServerError in
// errorTable. The SDK never returns it: the mapping matches the type.
var errServerAnswered = errors.New("the server answered with an error")

// errAppStopping: the request's context ended while the handler held it,
// which, with the client still there, means the app is stopping: at
// shutdown the app cancels the requests in flight. A client that went away
// gets the answer too, and does not read it; the router does not log it,
// since it wraps the context's error.
var errAppStopping = errors.New("the nebi app is stopping, and the sign-in ends with it")

// isServerError reports whether err is an answer of the server that no
// typed error of the SDK names.
func isServerError(err error) bool {
	var se *sdkserver.ServerError
	return errors.As(err, &se)
}

// serverErrorDetails are the details of CodeServerError: the server's
// normalized host, the status it answered and its error code. The
// server's own details are not passed on: they are the server's words, and
// nothing says they hold nothing secret.
func serverErrorDetails(err error) map[string]any {
	var se *sdkserver.ServerError
	if !errors.As(err, &se) {
		return nil
	}
	return map[string]any{"host": se.Host, "status": se.Status, "server_code": se.Code}
}

// signInID returns the sign-in ID in the path. An ID that is not a UUID
// names no sign-in.
func signInID(r *http.Request) (uuid.UUID, error) {
	return parseID(r.PathValue("id"), sdkserver.ErrSignInNotFound, "sign-in")
}

// signInWait returns the wait query parameter: zero when it is missing, and
// at most api.MaxSignInWait seconds.
func signInWait(r *http.Request) (time.Duration, error) {
	raw := r.URL.Query().Get("wait")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, invalidParameter("wait", raw, "it must be a whole number of seconds, 0 or more")
	}
	return time.Duration(min(n, api.MaxSignInWait)) * time.Second, nil
}

// serverProbe godoc
//
//	@Summary		Ask a server how it authenticates
//	@Description	Normalizes the URL and asks the server how it authenticates: none (authentication disabled: connect without a token) or oidc (start a sign-in, or connect with an access token). It stores nothing.
//	@Tags			server
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.ServerURLRequest	true	"The server's URL"
//	@Success		200		{object}	api.ServerInfo
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_server_url"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/probe [post]
func (s *server) serverProbe(w http.ResponseWriter, r *http.Request) error {
	var req api.ServerURLRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	info, err := s.opts.Server.Probe(r.Context(), req.URL)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerInfo(info))
	return nil
}

// serverConnect godoc
//
//	@Summary		Connect to a server
//	@Description	Connects with no credentials, to a server with authentication disabled, or with an access token from the server's identity provider, which is never refreshed. The token is write-only: no response returns it, and it is never logged. Nothing is stored until the server has accepted the credentials. A stored connection, to this server or another, is replaced only when this succeeds; a failed attempt leaves it as it was. Projects and their links are not touched. To connect by signing in, use POST /server/sign-ins.
//	@Tags			server
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.ConnectServerRequest	true	"The server's URL, and a token for a server that needs one"
//	@Success		200		{object}	api.ServerConnection
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		409		{object}	api.ErrorResponse	"server_auth_required (no token, and the server needs one), server_auth_not_supported (a token, and the server has authentication disabled), server_auth_failed (the server refused the token), secret_store_not_configured (a token, and there is no OS keyring and no NEBI_SECRETS_KEY), or secret_key_invalid"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_server_url"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error"
//	@Router			/server/connect [post]
func (s *server) serverConnect(w http.ResponseWriter, r *http.Request) error {
	var req api.ConnectServerRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	conn, err := s.opts.Server.Connect(r.Context(), sdkserver.ConnectRequest{URL: req.URL, Token: req.Token})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerConnection(conn))
	return nil
}

// signInStart godoc
//
//	@Summary		Start a sign-in to a server
//	@Description	Starts a device sign-in with the identity provider of the server at the URL. The user opens verification_uri_complete, or verification_uri and types user_code, in a browser; GET /server/sign-ins/{id} waits for that and returns the stored connection. There is one pending sign-in at a time: starting one drops the previous one. A pending sign-in lives in this process's memory and does not survive a restart. Nothing is stored until the user approves and the server accepts the token. A stored connection is replaced only then. A sign-in whose request the client gave up on before the answer, as on Ctrl-C, is cancelled: nobody knows its ID.
//	@Tags			server
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.ServerURLRequest	true	"The server's URL"
//	@Success		201		{object}	api.SignIn
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		409		{object}	api.ErrorResponse	"server_auth_not_supported (the server has authentication disabled: connect without a token), secret_store_not_configured (there is no OS keyring and no NEBI_SECRETS_KEY to keep the tokens in), or secret_key_invalid"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_server_url"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable (the server or its identity provider), unsupported_server, or server_error"
//	@Router			/server/sign-ins [post]
func (s *server) signInStart(w http.ResponseWriter, r *http.Request) error {
	var req api.ServerURLRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	signIn, err := s.opts.Server.StartSignIn(r.Context(), req.URL)
	if err != nil {
		return err
	}
	if reqErr := r.Context().Err(); reqErr != nil {
		// The client went away, as on Ctrl-C, while the sign-in started:
		// it never learns the sign-in, which would otherwise poll the
		// identity provider until its code expires.
		cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), orphanCancelWait)
		defer cancel()
		return errors.Join(reqErr, s.opts.Server.CancelSignIn(cancelCtx, signIn.ID))
	}
	writeJSON(w, http.StatusCreated, apiconv.SignIn(signIn))
	return nil
}

// orphanCancelWait bounds the cancel of a sign-in whose client went away.
// It waits for nothing but a store of the connection in flight, which a
// sign-in that just started does not have.
const orphanCancelWait = 5 * time.Second

// signInGet godoc
//
//	@Summary		Get or wait for a sign-in
//	@Description	Returns pending while the user has not approved the sign-in, and approved with the stored connection once they have. With wait, the request is held until the status changes, for at most that many seconds and never more than 30, and then answers pending. A refused or expired sign-in is an error, not a status. An approved sign-in keeps answering approved until another one starts.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string	true	"Sign-in ID"	format(uuid)
//	@Param			wait	query		int		false	"Seconds to wait for the status to change, at most 30"	minimum(0)
//	@Success		200		{object}	api.SignInStatus
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404		{object}	api.ErrorResponse	"sign_in_not_found: no pending sign-in has that ID, because it was cancelled, replaced by a newer one, or started before a restart"
//	@Failure		409		{object}	api.ErrorResponse	"sign_in_denied, sign_in_expired, server_auth_failed (the server refused the token the sign-in got), secret_store_not_configured or secret_key_invalid"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_parameter: wait is not a whole number of seconds, 0 or more"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error"
//	@Failure		503		{object}	api.ErrorResponse	"app_stopping: the app stopped while it held the request, and the pending sign-in, which lives in its memory, is gone"
//	@Router			/server/sign-ins/{id} [get]
func (s *server) signInGet(w http.ResponseWriter, r *http.Request) error {
	id, err := signInID(r)
	if err != nil {
		return err
	}
	wait, err := signInWait(r)
	if err != nil {
		return err
	}
	// The connection's HTTP server has no write timeout, so a request can
	// be held for MaxSignInWait. A context that has already ended asks
	// without waiting.
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	conn, err := s.opts.Server.WaitSignIn(ctx, id)
	if err != nil && ctx.Err() != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
		if reqErr := r.Context().Err(); reqErr != nil {
			// The request ended, not the wait: the app is stopping, or
			// the client went away.
			return fmt.Errorf("%w: %w", errAppStopping, reqErr)
		}
		writeJSON(w, http.StatusOK, apiconv.SignInStatus(nil))
		return nil
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.SignInStatus(conn))
	return nil
}

// signInCancel godoc
//
//	@Summary		Cancel a sign-in
//	@Description	Drops a pending sign-in: a request waiting for it gets sign_in_not_found, and approving the code afterwards connects nothing. A sign-in that was already approved, with its connection stored, is not dropped: the answer is 409 sign_in_approved, the connection is kept, and GET /server/sign-ins/{id} still answers approved with it. Disconnect with DELETE /server.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path	string	true	"Sign-in ID"	format(uuid)
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"sign_in_not_found"
//	@Failure		409	{object}	api.ErrorResponse	"sign_in_approved: the sign-in was approved before the cancel, and its connection is stored"
//	@Router			/server/sign-ins/{id} [delete]
func (s *server) signInCancel(w http.ResponseWriter, r *http.Request) error {
	id, err := signInID(r)
	if err != nil {
		return err
	}
	if err := s.opts.Server.CancelSignIn(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// serverGet godoc
//
//	@Summary		Get the server connection
//	@Description	Returns the stored connection, or null when this machine is not connected to a server, and where the tokens are kept. It never contacts the server: a connection means a URL and credentials are stored, not that the server can be reached. A client learns that from auth_expired, unreachable_since and the calls that use the server. It never fails for lack of a connection, and it returns no token.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.ServerStatus
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Router			/server [get]
func (s *server) serverGet(w http.ResponseWriter, r *http.Request) error {
	conn, err := s.opts.Server.GetConnection(r.Context())
	if errors.Is(err, sdkserver.ErrNotConnected) {
		conn, err = nil, nil
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerStatus(conn, s.opts.Server.SecretStoreKind()))
	return nil
}

// serverVerify godoc
//
//	@Summary		Verify the server connection
//	@Description	Asks the server who the client is, with the stored credentials, refreshing them when they are about to expire, and updates username, email and verified_at. A server that refuses them, when they cannot be refreshed, is a 409 server_auth_expired, and the connection is kept with auth_expired set; a server that cannot be reached is a 502 server_unreachable and sets unreachable_since. Neither is a 401, which would mean the session token is bad.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.ServerConnection
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		409	{object}	api.ErrorResponse	"not_connected, server_auth_expired, or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error"
//	@Router			/server/verify [post]
func (s *server) serverVerify(w http.ResponseWriter, r *http.Request) error {
	conn, err := s.opts.Server.Verify(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerConnection(conn))
	return nil
}

// serverDisconnect godoc
//
//	@Summary		Disconnect from the server
//	@Description	Removes the connection, its tokens and this machine's copy of the server project list. It never contacts the server and revokes nothing at the identity provider. Projects, their versions and their links stay: connecting to the same URL again picks the links up. The API does not ask for confirmation. If the tokens cannot be deleted, the connection is kept.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		409	{object}	api.ErrorResponse	"not_connected, or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/server [delete]
func (s *server) serverDisconnect(w http.ResponseWriter, r *http.Request) error {
	if err := s.opts.Server.Disconnect(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
