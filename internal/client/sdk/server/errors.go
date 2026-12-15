package server

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// Errors returned by the service. Callers match them with errors.Is; the
// returned error usually wraps one of them with detail. No error message
// contains a token or the URL the caller typed: a message names the
// server's normalized host, or nothing. The secret store's errors
// (secrets.ErrSecretStore, secrets.ErrNoSecretStore and
// secrets.ErrSecretKey) are declared in internal/client/secrets and are
// returned as they are.
var (
	// ErrNotConnected: there is no connection.
	ErrNotConnected = errors.New("not connected to a server")
	// ErrInvalidURL: the server URL has no host, a scheme other than http
	// or https, user info, a query or a fragment, or cannot be parsed.
	ErrInvalidURL = errors.New("invalid server URL")
	// ErrUnreachable: the server or the identity provider could not be
	// reached, or answered that it is unavailable (502, 503 or 504).
	ErrUnreachable = errors.New("the server could not be reached")
	// ErrUnsupportedServer: the URL answers but is not a nebi server this
	// client can use: it has no auth/config, reports an auth type the
	// client does not know, or answers a request with something other
	// than the spec's shape.
	ErrUnsupportedServer = errors.New("not a nebi server this client can use")
	// ErrAuthRequired: Connect with no token to a server that needs one,
	// or with no username and no token to a dummy server.
	ErrAuthRequired = errors.New("the server requires authentication: sign in or pass a token")
	// ErrAuthNotSupported: Connect with a username or groups to a server
	// that is not a dummy server, or StartSignIn to a dummy server.
	ErrAuthNotSupported = errors.New("the server does not take this way of authenticating")
	// ErrAuthFailed: the server refused the token that was passed to
	// Connect, or the one a sign-in got.
	ErrAuthFailed = errors.New("the server refused the token")
	// ErrAuthExpired: the stored credentials no longer work and could not
	// be refreshed. The connection is kept, with AuthExpired set; the user
	// signs in again.
	ErrAuthExpired = errors.New("the server credentials have expired: sign in again")
	// ErrSignInNotFound: no pending sign-in has that ID. A sign-in that was
	// cancelled, or dropped by a newer one or by a successful connect or
	// disconnect, is not found either.
	ErrSignInNotFound = errors.New("no pending sign-in has that ID")
	// ErrSignInDenied: the user refused the sign-in.
	ErrSignInDenied = errors.New("the sign-in was refused")
	// ErrSignInExpired: the code expired before the user approved it.
	ErrSignInExpired = errors.New("the sign-in code expired before it was approved")
	// ErrSignInApproved: CancelSignIn came too late. The sign-in was
	// approved and its connection is stored, and kept.
	ErrSignInApproved = errors.New("the sign-in was already approved, and the connection is stored")

	// ErrNotLinked: the project has no link on the connected server.
	ErrNotLinked = errors.New("the project is not linked to a project on the connected server")
	// ErrServerProjectGone: the linked project no longer exists on the
	// server. The link is kept and marked gone; removing it is up to the
	// user.
	ErrServerProjectGone = errors.New("the linked project no longer exists on the server")
	// ErrForbidden: the signed-in user cannot view or edit the server
	// project. A refresh marks the link denied.
	ErrForbidden = errors.New("the signed-in user has no access to the project on the server")
	// ErrVersionRejected: the server refused a version's IDs, creation time
	// or files, or a version read from the server does not match its ID.
	ErrVersionRejected = errors.New("a version was rejected")
	// ErrNotLatest: a push whose oldest version does not build on the
	// server's latest version. It is returned as a *NotLatestError, which
	// carries the versions this machine is missing.
	ErrNotLatest = errors.New("the versions to push do not build on the server's latest version")
	// ErrTagConflict: a push would change a tag that was also changed on the
	// server since the two last agreed, and the push was not told to
	// overwrite it. It is returned as a *TagConflictError, which names the
	// tags.
	ErrTagConflict = errors.New("a tag was changed here and on the server")
	// ErrNothingToPush: the version, its tags and its publication records
	// are already on the server.
	ErrNothingToPush = errors.New("nothing to push: the version, its tags and its publication records are on the server")
	// ErrServerNameTaken: a first push names a project that exists on the
	// server, whether or not the user can see it.
	ErrServerNameTaken = errors.New("the server has a project with that name")
	// ErrDiverged: a pull of a project with unpushed versions that are not
	// based on the server's latest version. Nothing is pulled. It is
	// returned as a *DivergedError, which carries the versions this machine
	// is missing.
	ErrDiverged = errors.New("the project's unpushed versions and the server's versions have diverged")
	// ErrNothingToRebase: a rebase of a project whose unpushed versions
	// all build on the server's latest version, none of them dated after
	// this machine's clock, or that has no unpushed version.
	ErrNothingToRebase = errors.New("nothing to rebase: no unpushed version needs a rebase")
)

// NotLatestError is ErrNotLatest with what the client is missing: the
// versions of the server's line that are not on this machine, the first
// first, each with who pushed it, when, and the requested packages it
// changed (assumption 9 of https://github.com/nebari-dev/nebi/issues/733).
type NotLatestError struct {
	// Host is the server's normalized host.
	Host string
	// LatestVersionID is the server's latest version.
	LatestVersionID string
	// Missing is never empty.
	Missing []MissingVersion
	// MissingCount is how many versions this machine is missing: the
	// length of Missing, unless the copy of the server's line could not be
	// refreshed after the server refused a push. Missing then holds the
	// versions the server's refusal listed (at most 100) that are not on
	// this machine, and MissingCount the count the refusal gave less the
	// listed versions that are on this machine, which can be larger than
	// the length of Missing; a refresh reads the rest.
	MissingCount int
	// MissingCountAtMost is true when MissingCount is only an upper bound:
	// the refusal counted versions it did not list, and some of those may
	// be on this machine. That is so when the server did not find the
	// pushed version's base in its line, and counted from its first
	// version, or when some of the versions it listed are on this machine.
	MissingCountAtMost bool
}

// Error says how many versions the server has that this machine lacks, and
// the two ways out.
func (e *NotLatestError) Error() string {
	n := max(e.MissingCount, len(e.Missing))
	noun := "versions"
	if n == 1 {
		noun = "version"
	}
	bound := ""
	if e.MissingCountAtMost {
		bound = "up to "
	}
	return fmt.Sprintf("%v: %s has %s%d %s this machine does not have; rebase the unpushed versions onto them, or discard the unpushed versions", ErrNotLatest, e.Host, bound, n, noun)
}

// Unwrap makes errors.Is(err, ErrNotLatest) true.
func (e *NotLatestError) Unwrap() error { return ErrNotLatest }

// DivergedError is ErrDiverged with what the client is missing: the
// versions of the server's line that are not on this machine, the first
// first, each with who pushed it, when, and the requested packages it
// changed, as a NotLatestError carries them
// (https://github.com/nebari-dev/nebi/issues/733, assumption 26).
type DivergedError struct {
	// Host is the server's normalized host.
	Host string
	// LatestVersionID is the server's latest version.
	LatestVersionID string
	// Unpushed counts the versions on this machine that are not on the
	// server.
	Unpushed int
	// Missing is never empty.
	Missing []MissingVersion
}

// Error says how many versions each side has that the other lacks, that
// nothing was pulled, and the two ways out.
func (e *DivergedError) Error() string {
	verb := "are"
	if e.Unpushed == 1 {
		verb = "is"
	}
	return fmt.Sprintf("%v: %s has %s this machine does not have, and this machine has %s that %s not on the server; nothing was pulled; rebase the unpushed versions onto the server's, or discard the unpushed versions",
		ErrDiverged, e.Host, versions(len(e.Missing)), versions(e.Unpushed), verb)
}

// Unwrap makes errors.Is(err, ErrDiverged) true.
func (e *DivergedError) Unwrap() error { return ErrDiverged }

// versions is "1 version" or "n versions".
func versions(n int) string {
	if n == 1 {
		return "1 version"
	}
	return fmt.Sprintf("%d versions", n)
}

// TagConflictError is ErrTagConflict with the tags: each as this machine
// knows it, with where it is here (VersionID) and on the server
// (ServerVersionID), "" for no version.
type TagConflictError struct {
	Tags []TagSync
}

// Error names the tags.
func (e *TagConflictError) Error() string {
	names := make([]string, len(e.Tags))
	for i, t := range e.Tags {
		names[i] = t.Name
	}
	return fmt.Sprintf("%v: %s; push again with the tags overwritten to replace the server's", ErrTagConflict, strings.Join(names, ", "))
}

// Unwrap makes errors.Is(err, ErrTagConflict) true.
func (e *TagConflictError) Unwrap() error { return ErrTagConflict }

// ServerError is an answer of the server with a status of 400 or more that
// no other error of this package names, such as a 404 not_found or a 500
// internal_error. Code is the server's error code, or, when the body is not
// the server's error shape (a proxy, or a server at the head of
// https://github.com/nebari-dev/nebi/pull/599), the code the status stands
// for, or "" when the status stands for none.
type ServerError struct {
	// Host is the server's normalized host.
	Host   string
	Status int
	Code   string
	// Details are the error's details from the server's body. Empty when
	// the body is not the server's error shape.
	Details map[string]any
	// fromBody is true when Code came from a body in the server's error
	// shape, false when it stands for the status (a proxy's page, say).
	fromBody bool
}

// Error names the host, the status and the code. It does not repeat the
// server's message.
func (e *ServerError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("server %s answered %d", e.Host, e.Status)
	}
	return fmt.Sprintf("server %s answered %d %s", e.Host, e.Status, e.Code)
}

// ErrConcurrentChange: the project or the copy of the server's line
// changed on this machine while a push, pull, rebase or reset ran, as when
// another process recorded a version, refreshed the copy or made the link
// at the same time. Nothing that was done is undone; running the operation
// again works from what is there now.
var ErrConcurrentChange = errors.New("the project changed while the operation ran; run it again")

// concurrentError is an error of this package that means
// ErrConcurrentChange: errors.Is matches both it and ErrConcurrentChange,
// and its message is its own.
type concurrentError string

func (e concurrentError) Error() string { return string(e) }

// Is makes errors.Is(err, ErrConcurrentChange) true.
func (e concurrentError) Is(target error) bool { return target == ErrConcurrentChange }

// Why a version was rejected: VersionRejectedError.Reason.
const (
	// RejectedIDMismatch: the version's ID or content hash does not match
	// its base, files, author and creation time.
	RejectedIDMismatch = "id_mismatch"
	// RejectedInvalidFiles: its pixi.toml does not parse, or its pixi.lock
	// is empty or missing.
	RejectedInvalidFiles = "invalid_files"
	// RejectedCreationTime: it is dated more than five minutes after the
	// server's clock. Correct the clock and rebase.
	RejectedCreationTime = "creation_time"
	// RejectedConflicting: the server's version has the ID of a version
	// this machine knows, with another base, author, creation time or
	// content hash.
	RejectedConflicting = "conflicting_version"
)

// VersionRejectedError is ErrVersionRejected with the version and why: the
// server refused it (Host is set), or this machine found that a version the
// server sent does not match its ID (Host is empty).
type VersionRejectedError struct {
	// VersionID is the full ID of the version.
	VersionID string
	// Reason is one of the Rejected constants.
	Reason string
	// Host is the normalized host of the server that refused the version;
	// empty when this machine rejected what the server sent.
	Host string
	// ServerTime is the server's clock as it reported it, for
	// RejectedCreationTime; empty otherwise.
	ServerTime string
	msg        string
}

// Error says which version was rejected and why.
func (e *VersionRejectedError) Error() string { return ErrVersionRejected.Error() + ": " + e.msg }

// Unwrap makes errors.Is(err, ErrVersionRejected) true.
func (e *VersionRejectedError) Unwrap() error { return ErrVersionRejected }

// rejected returns a *VersionRejectedError with the message format and
// args.
func rejected(id, reason, host, serverTime, format string, args ...any) error {
	return &VersionRejectedError{VersionID: id, Reason: reason, Host: host, ServerTime: serverTime, msg: fmt.Sprintf(format, args...)}
}

// rejectedHere is err, or, when sdk/local refused a version from the
// server because it does not match its ID or content hash, the
// *VersionRejectedError with the version's ID and RejectedIDMismatch that
// says so, as a version the refresh refuses is.
func rejectedHere(err error) error {
	var mismatch *local.VersionIDMismatchError
	if !errors.As(err, &mismatch) {
		return err
	}
	return rejected(mismatch.VersionID, RejectedIDMismatch, "", "", "%v", mismatch)
}
