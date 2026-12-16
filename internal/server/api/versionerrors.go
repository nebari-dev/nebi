package api

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The details of the refusals of https://github.com/nebari-dev/nebi/issues/733,
// for coreErrors. Each is built from its *Details type in apigen, so it
// has the shape the spec gives it.

// notFoundDetails are the details of a 404 not_found: a
// VersionNotFoundDetails for a version that is not in a project's line, a
// SubjectNotFoundDetails for a user or a group the server does not have
// (access.go), and none for anything else, such as a project that does
// not exist, so a client tells them apart.
func notFoundDetails(err error) (map[string]any, error) {
	v, ok := errors.AsType[*core.VersionNotFoundError](err)
	if !ok {
		return subjectNotFoundDetails(err)
	}
	return detailsOf(apigen.VersionNotFoundDetails{VersionID: v.VersionID})
}

// invalidFieldDetails are the details of a 400 invalid_body for one
// field: its name.
func invalidFieldDetails(err error) (map[string]any, error) {
	f, ok := errors.AsType[*core.InvalidFieldError](err)
	if !ok {
		return nil, nil
	}
	return map[string]any{"field": f.Name}, nil
}

// notLatestDetails are a NotLatestDetails: the latest version and the
// versions the push is missing.
func notLatestDetails(err error) (map[string]any, error) {
	e, ok := errors.AsType[*core.NotLatestError](err)
	if !ok {
		return nil, nil
	}
	missing := make([]apigen.Version, len(e.Missing))
	for i, v := range e.Missing {
		missing[i] = toVersion(v)
	}
	return detailsOf(apigen.NotLatestDetails{
		LatestVersionID: e.LatestVersionID,
		BaseInLine:      e.BaseInLine,
		Missing:         missing,
		MissingCount:    e.MissingCount,
	})
}

// tagConflictDetails are a TagConflictDetails: the tag as the server has
// it, left out when it has none.
func tagConflictDetails(err error) (map[string]any, error) {
	e, ok := errors.AsType[*core.TagConflictError](err)
	if !ok {
		return nil, nil
	}
	var d apigen.TagConflictDetails
	if e.Current != nil {
		t := toTag(*e.Current)
		d.Tag = &t
	}
	return detailsOf(d)
}

// creationTimeDetails are an InvalidCreationTimeDetails: the server's
// clock when it refused the version.
func creationTimeDetails(err error) (map[string]any, error) {
	e, ok := errors.AsType[*core.CreationTimeError](err)
	if !ok {
		return nil, nil
	}
	return detailsOf(apigen.InvalidCreationTimeDetails{ServerTime: e.ServerTime})
}

// detailsOf is v, a *Details type of apigen, as the details object of an
// error response. It fails when v cannot be written as JSON, as a time
// outside the years 0000 to 9999 cannot: that is a server bug, which
// toAPIError answers as a 500, never as the refusal with broken details.
func detailsOf(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("writing the details %T: %w", v, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("reading back the details %T: %w", v, err)
	}
	return m, nil
}
