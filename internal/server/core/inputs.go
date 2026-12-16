package core

import (
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// The checks on the values a client sends that the database or the JSON
// of a response could not hold as they are. Each one refuses the value
// before it reaches the database, the same way on both drivers.

// minCreationTime and maxCreationTime bound a creation time, in UTC: the
// times JSON writes (RFC 3339 has four-digit years) and both databases
// store and give back unchanged. A time outside them, such as
// 0000-01-01T00:00:00+01:00, which is year -1 in UTC, would be stored and
// then break every response that holds it.
var (
	minCreationTime = time.Date(0, time.January, 1, 0, 0, 0, 0, time.UTC)
	maxCreationTime = time.Date(9999, time.December, 31, 23, 59, 59, 999999000, time.UTC)
)

// inTimeRange says whether t, in UTC, is between minCreationTime and
// maxCreationTime.
func inTimeRange(t time.Time) bool {
	return !t.Before(minCreationTime) && !t.After(maxCreationTime)
}

// checkCreationTime refuses a creation time the server cannot store and
// give back unchanged, as an *InvalidFieldError for field: one outside
// minCreationTime and maxCreationTime, and the zero time, which is what a
// missing created_at decodes to and which the database would replace with
// the server's clock, so the version's ID would no longer match it. The
// rule on the creation time itself, at most MaxCreationTimeAhead after the
// server's clock, is checked after the files and the IDs (PushVersion).
func checkCreationTime(at time.Time, field string) error {
	if at.IsZero() {
		return invalidField(field, "a version needs a creation time")
	}
	if !inTimeRange(at) {
		return invalidField(field, "a creation time is from "+minCreationTime.Format(time.RFC3339Nano)+
			" to "+maxCreationTime.Format(time.RFC3339Nano)+" in UTC")
	}
	return nil
}

// inputKind says how a string a client sent is refused when it is not
// valid.
type inputKind int

const (
	// inField is a field of a request body: an *InvalidFieldError, a 400
	// invalid_body with the field's name.
	inField inputKind = iota
	// inParameter is a query or path parameter: an
	// *InvalidParameterError, a 422 invalid_parameter.
	inParameter
	// inFile is pixi.toml or pixi.lock: ErrInvalidVersion, a 422
	// invalid_version. Both are text: TOML and YAML hold no NUL and are
	// UTF-8.
	inFile
)

// input is one string a client sent, named as the API spells it.
type input struct {
	name  string
	value string
	kind  inputKind
	// max is the most characters it may have, from internal/artifact; 0
	// is no bound.
	max int
}

// checkInputs refuses the first of ins that is not text both drivers
// store as it is (storable): Postgres refuses a NUL byte or invalid UTF-8
// in text, which would be a 500, and SQLite would keep it. It refuses one
// with more characters than its bound too, so that no response that holds
// it, such as a page of versions, grows without bound. Every function
// of core that takes a string from a client runs it on what its request
// type's inputs method lists, before the string reaches a query, so a
// field added to a request type is checked once it is listed there; a
// test fails while it is not (TestInputsListEveryString).
func checkInputs(ins []input) error {
	for _, in := range ins {
		problem := ""
		switch {
		case !storable(in.value):
			problem = "is not valid UTF-8 text, or holds a NUL character"
		case in.max > 0 && utf8.RuneCountInString(in.value) > in.max:
			problem = fmt.Sprintf("is longer than %d characters", in.max)
		default:
			continue
		}
		switch in.kind {
		case inParameter:
			return invalidParameter(in.name, in.value, problem)
		case inFile:
			return fmt.Errorf("%w: %s %s", ErrInvalidVersion, in.name, problem)
		default:
			return invalidField(in.name, problem)
		}
	}
	return nil
}

// optional is the value of an optional string, "" when it is nil.
func optional(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// inputs are the strings of a pushed version, its fields named with
// prefix, such as "version." in a first push.
func (v PushedVersion) inputs(prefix string) []input {
	ins := []input{
		{name: prefix + "id", value: v.ID},
		{name: prefix + "base_version_id", value: optional(v.BaseVersionID)},
		{name: prefix + "content_hash", value: v.ContentHash},
		{name: prefix + "author", value: v.Author, max: artifact.MaxAuthorLen},
		{name: prefix + "description", value: v.Description, max: artifact.MaxDescriptionLen},
		{name: "pixi.toml", value: v.Manifest, kind: inFile},
		{name: "pixi.lock", value: v.Lock, kind: inFile},
	}
	for i, rp := range v.Publications {
		ins = append(ins, rp.inputs(fmt.Sprintf("%spublications[%d].", prefix, i))...)
	}
	return ins
}

// inputs are the strings of a first push.
func (r CreateProjectRequest) inputs() []input {
	return append([]input{{name: "name", value: r.Name}}, r.Version.inputs("version.")...)
}

// inputs are the strings of a publication record in a body, its fields
// named with prefix.
func (r ReportedPublication) inputs(prefix string) []input {
	return []input{
		{name: prefix + "host", value: r.Host, max: artifact.MaxRegistryHostLen},
		{name: prefix + "repository", value: r.Repository, max: artifact.MaxRepositoryLen},
		{name: prefix + "tag", value: r.Tag, max: artifact.MaxRegistryTagLen},
		{name: prefix + "digest", value: r.Digest, max: artifact.MaxDigestLen},
	}
}

// inputs are the strings of a publication record write.
func (r SetPublicationRequest) inputs() []input {
	rp := ReportedPublication{PublicationRef: r.PublicationRef, Digest: r.Digest}
	return append([]input{{name: "version_id", value: r.VersionID}}, rp.inputs("")...)
}

// inputs are the strings of a reference in the query of a delete.
func (r PublicationRef) inputs() []input {
	return []input{
		{name: "host", value: r.Host, kind: inParameter, max: artifact.MaxRegistryHostLen},
		{name: "repository", value: r.Repository, kind: inParameter, max: artifact.MaxRepositoryLen},
		{name: "tag", value: r.Tag, kind: inParameter, max: artifact.MaxRegistryTagLen},
	}
}

// inputs are the strings of a tag write: the tag's name is in the path.
func (r SetTagRequest) inputs() []input {
	return []input{
		{name: "tag", value: r.Name, kind: inParameter},
		{name: "version_id", value: r.VersionID},
		{name: "expected_version_id", value: optional(r.ExpectedVersionID)},
	}
}

// inputs are the strings of a tag delete: all in the path and the query.
func (r RemoveTagRequest) inputs() []input {
	return []input{
		{name: "tag", value: r.Name, kind: inParameter},
		{name: "expected_version_id", value: optional(r.ExpectedVersionID), kind: inParameter},
	}
}

// inputs are the strings of a page request.
func (r PageRequest) inputs() []input {
	return []input{{name: "cursor", value: r.Cursor, kind: inParameter}}
}

// inputs are the strings of a search of users or groups. A search is at
// most as long as a group name.
func (r SearchRequest) inputs() []input {
	return append([]input{{name: "search", value: r.Search, kind: inParameter, max: MaxGroupNameBytes}}, r.Page.inputs()...)
}

// inputs are the strings of a version list request.
func (r ListVersionsRequest) inputs() []input {
	return append([]input{{name: "after", value: r.After, kind: inParameter}}, r.Page.inputs()...)
}
