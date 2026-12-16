package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
)

// Access to a project on the connected server, as
// https://github.com/nebari-dev/nebi/issues/742 specifies it ("Sharing
// from the client"): who has which role (ListAccess), giving or changing a
// role (SetAccess), removing it (RemoveAccess), and finding a user or a
// group to give one to (SearchUsers, SearchGroups). Each call asks the
// server and stores nothing (assumption 40): the server decides who may do
// what, and its refusals come back as the errors below.

// SubjectKind says whether a share is a user's or a group's.
type SubjectKind string

const (
	SubjectUser  SubjectKind = "user"
	SubjectGroup SubjectKind = "group"
)

// Valid reports whether k is SubjectUser or SubjectGroup.
func (k SubjectKind) Valid() bool { return k == SubjectUser || k == SubjectGroup }

// Valid reports whether r is one of the three roles.
func (r Role) Valid() bool { return r == RoleOwner || r == RoleEdit || r == RoleView }

// Subject is a user or a group on the server, as a share or the owners of
// a project name it.
type Subject struct {
	Kind SubjectKind `json:"kind"`
	// ID is the user's or the group's ID on the server, a UUID.
	ID string `json:"id"`
	// Name is the user's username or the group's name.
	Name string `json:"name"`
}

// UserRef is a user on the server: an ID and a username, never an email.
type UserRef struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// GroupRef is a group on the server.
type GroupRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Share is a role given to a user or a group on a server project.
type Share struct {
	Subject Subject
	Role    Role
	// GivenBy is the user who gave the share its role, and GivenAt when,
	// by the server's clock.
	GivenBy UserRef
	GivenAt time.Time
}

// Access is who has access to a server project, as the server answered.
type Access struct {
	// ServerProjectID is the project's ID on the server.
	ServerProjectID string
	// Role is the signed-in user's role on the project. A server admin is
	// told RoleOwner.
	Role Role
	// Shares are users first, then groups, each by name. Never nil.
	Shares []Share
}

// CanManage reports whether the signed-in user can change who has access:
// an owner of the project or a server admin, whom the server reports as
// an owner. Anyone can remove their own access.
func (a *Access) CanManage() bool { return a.Role == RoleOwner }

// AccessWrite is the answer to SetAccess.
type AccessWrite struct {
	// Share is the share as it is after a SetAccess; RemoveAccess leaves it
	// zero.
	Share Share
	// Changed is false when the write changed nothing: a SetAccess of the
	// role the subject already had (Share then says who gave it and when)
	// or a RemoveAccess of a subject with no share.
	Changed bool
	// PreviousRole is the role the subject had: "" for no share.
	PreviousRole Role
	// Access is who has access to the project after the write, as
	// ListAccess would answer: the server sends it with the write. Nil
	// when the signed-in user can no longer view the project: the share
	// they removed was what let them.
	Access *Access
}

// AccessTarget names the server project an access call is about: by its
// ID on the connected server, or by a local project, whose link to the
// connected server names it. Exactly one of the two is set.
type AccessTarget struct {
	// ServerProjectID is the project's ID on the connected server.
	ServerProjectID string
	// ProjectID is a local project linked to a project on the connected
	// server.
	ProjectID uuid.UUID
}

// SearchRequest asks for a page of the users or the groups whose name
// holds Search, ignoring case. An empty Search matches every one.
type SearchRequest struct {
	Search string
	// Limit is the most entries of the page: 0 for the server's default
	// (100), at most 500.
	Limit int
	// Cursor is the NextCursor of the page before, "" for the first.
	Cursor string
}

// UserPage is a page of a user search.
type UserPage struct {
	// Users are ordered by username. Never nil.
	Users []UserRef
	// NextCursor is "" on the last page.
	NextCursor string
}

// GroupPage is a page of a group search.
type GroupPage struct {
	// Groups are ordered by name. Never nil.
	Groups []GroupRef
	// NextCursor is "" on the last page.
	NextCursor string
}

// The refusals of the access calls. Each is returned as an *AccessError,
// which says more, and is matched with errors.Is.
var (
	// ErrLastOwner: the write would remove or lower the project's last
	// share with Owner, of a user or of a group.
	ErrLastOwner = errors.New("the project's last owner cannot be removed or lowered: give Owner to another user or group first")
	// ErrAccessForbidden: the server refused the signed-in user: they
	// cannot view the project, or they changed access to it and are
	// neither an owner of it nor a server admin.
	ErrAccessForbidden = errors.New("the server refused: only an owner of the project or a server admin can change who has access to it, and only someone who can view it can see who has")
	// ErrAccessNotFound: the server has no project with that ID (a server
	// project ID that is not a UUID included), or no user or group with
	// that ID. AccessError.SubjectKind is set for the second.
	ErrAccessNotFound = errors.New("not found on the server")
	// ErrInvalidParameter: a parameter of the call is not valid: a kind
	// that is not user or group, a subject ID that is not a UUID, a role
	// that is not one of the three, a limit out of range, or a search,
	// limit or cursor the server refused. AccessError.Parameter names it.
	ErrInvalidParameter = errors.New("invalid parameter")
)

// AccessError is a refusal of an access call: one of ErrLastOwner,
// ErrAccessForbidden, ErrAccessNotFound and ErrInvalidParameter, which
// Unwrap returns.
type AccessError struct {
	// Err is the refusal.
	Err error
	// Host is the server's normalized host when the server refused; empty
	// when this machine refused before asking.
	Host string
	// ServerProjectID is the project the call was about; empty for a
	// search.
	ServerProjectID string
	// SubjectKind and SubjectID name the user or the group the server does
	// not have, for ErrAccessNotFound; empty when the server has no such
	// project.
	SubjectKind SubjectKind
	SubjectID   string
	// Parameter names the parameter that is not valid, for
	// ErrInvalidParameter, when it is known. Value is its value when this
	// machine refused it.
	Parameter string
	Value     string
	msg       string
}

func (e *AccessError) Error() string { return e.msg }

// Unwrap makes errors.Is(err, e.Err) true.
func (e *AccessError) Unwrap() error { return e.Err }

// badParameter is the ErrInvalidParameter of a parameter this machine
// refused.
func badParameter(name, value, why string) error {
	return &AccessError{Err: ErrInvalidParameter, Parameter: name, Value: value,
		msg: fmt.Sprintf("%v %s %.64q: %s", ErrInvalidParameter, name, value, why)}
}

// accessParameters are the parameters the server can name in an
// invalid_parameter of an access call.
var accessParameters = map[string]bool{"kind": true, "subject_id": true, "search": true, "limit": true, "cursor": true}

// accessError turns the server's refusal of an access call about the
// project projectID, "" for a search, into an *AccessError, and returns any
// other error as it is. Only an answer in the server's error shape counts,
// as for a link (linkError): a 404 or a 403 from a proxy says nothing about
// the project.
func accessError(c *apiClient, err error, projectID string) error {
	var se *ServerError
	if !errors.As(err, &se) || !se.fromBody {
		return err
	}
	what := "the search"
	if projectID != "" {
		what = "project " + projectID
	}
	out := &AccessError{Host: c.host, ServerProjectID: projectID}
	switch {
	case se.Status == http.StatusConflict && se.Code == string(serverapi.ErrorCodeLastOwner):
		out.Err = ErrLastOwner
		out.msg = fmt.Sprintf("%v (%s, %s)", ErrLastOwner, c.host, what)
	case se.Status == http.StatusForbidden && se.Code == string(serverapi.ErrorCodeForbidden):
		out.Err = ErrAccessForbidden
		out.msg = fmt.Sprintf("%v (%s, %s)", ErrAccessForbidden, c.host, what)
	case se.Status == http.StatusNotFound && se.Code == string(serverapi.ErrorCodeNotFound) && projectID != "":
		out.Err = ErrAccessNotFound
		kind, _ := se.Details["subject_kind"].(string)
		id, _ := se.Details["subject_id"].(string)
		if _, perr := uuid.Parse(id); SubjectKind(kind).Valid() && perr == nil {
			out.SubjectKind, out.SubjectID = SubjectKind(kind), id
			who := "a user who has signed in to the server once"
			if out.SubjectKind == SubjectGroup {
				who = "a group that a sign-in to the server listed"
			}
			out.msg = fmt.Sprintf("%v: %s has no %s with the ID %s; only %s can be given access", ErrAccessNotFound, c.host, kind, id, who)
		} else {
			out.msg = fmt.Sprintf("%v: %s has no project %s; it was deleted, or its ID is wrong", ErrAccessNotFound, c.host, projectID)
		}
	case se.Status == http.StatusUnprocessableEntity && se.Code == string(serverapi.ErrorCodeInvalidParameter):
		out.Err = ErrInvalidParameter
		if p, _ := se.Details["parameter"].(string); accessParameters[p] {
			out.Parameter = p
		}
		out.msg = fmt.Sprintf("%v: %s refused the parameter %s of %s", ErrInvalidParameter, c.host, out.Parameter, what)
	default:
		return err
	}
	return out
}

// accessProject returns the ID on the connected server of the project t
// names, with c the client for the stored connection: t.ServerProjectID,
// in its canonical form, or the project of the local project's link to
// the connected server. It returns an *AccessError for ErrAccessNotFound
// when the server project ID is not a UUID, and for a local project
// local.ErrNotFound or ErrNotLinked.
func (s *Service) accessProject(ctx context.Context, c *apiClient, t AccessTarget) (string, error) {
	if (t.ProjectID == uuid.Nil) == (t.ServerProjectID == "") {
		return "", errors.New("server: an access call names a server project or a local project, and not both")
	}
	if t.ProjectID != uuid.Nil {
		link, err := s.activeLink(ctx, c, t.ProjectID)
		if err != nil {
			return "", err
		}
		return link.ServerProjectID, nil
	}
	id, err := uuid.Parse(t.ServerProjectID)
	if err != nil {
		// An ID that is not a UUID names no project, as the server
		// answers for one that is not there.
		return "", &AccessError{Err: ErrAccessNotFound, ServerProjectID: t.ServerProjectID,
			msg: fmt.Sprintf("%v: %.64q is not a server project ID", ErrAccessNotFound, t.ServerProjectID)}
	}
	return id.String(), nil
}

// checkSubject refuses a kind that is not user or group and a subject ID
// that is not a UUID, and returns the ID in its canonical form.
func checkSubject(kind SubjectKind, subjectID string) (string, error) {
	if !kind.Valid() {
		return "", badParameter("kind", string(kind), "a share is given to a user or a group")
	}
	id, err := uuid.Parse(subjectID)
	if err != nil {
		return "", badParameter("subject_id", subjectID, "the ID of a user or a group is a UUID")
	}
	return id.String(), nil
}

// ListAccess asks the server who has access to the project t names, and
// the signed-in user's role on it. It needs Can view on the project.
//
// It returns ErrNotConnected, ErrAuthExpired and ErrUnreachable from the
// connection; for a local project local.ErrNotFound and ErrNotLinked; an
// *AccessError for ErrAccessForbidden, ErrAccessNotFound (the project is
// not on the server) and ErrInvalidParameter; ErrUnsupportedServer for an
// answer that is not the spec's; and a *ServerError for any other refusal.
func (s *Service) ListAccess(ctx context.Context, t AccessTarget) (*Access, error) {
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.accessProject(ctx, c, t)
	if err != nil {
		return nil, err
	}
	resp, err := c.api.ListAccessWithResponse(ctx, id)
	list, err := decoded(c, resp, err, func() *serverapi.AccessList { return resp.JSON200 })
	if err != nil {
		return nil, accessError(c, err, id)
	}
	return accessOf(c.host, id, *list)
}

// accessOf checks a project's access list, of a GET or of a write's
// answer, and returns it.
func accessOf(host, id string, list serverapi.AccessList) (*Access, error) {
	role := Role(list.Role)
	if !role.Valid() || list.Shares == nil {
		return nil, fmt.Errorf("%w: %s answered the access to project %s with no shares or the role %.16q", ErrUnsupportedServer, host, id, string(list.Role))
	}
	out := &Access{ServerProjectID: id, Role: role, Shares: make([]Share, 0, len(list.Shares))}
	for _, sh := range list.Shares {
		share, err := shareOf(host, sh)
		if err != nil {
			return nil, err
		}
		out.Shares = append(out.Shares, share)
	}
	return out, nil
}

// accessWriteOf checks what the server answered a write of access: the
// role the subject had and, unless the signed-in user can no longer view
// the project, its access list.
func accessWriteOf(host, id string, w serverapi.AccessWriteResult) (*AccessWrite, error) {
	out := &AccessWrite{Changed: w.Changed}
	if w.PreviousRole != nil {
		if out.PreviousRole = Role(*w.PreviousRole); !out.PreviousRole.Valid() {
			return nil, fmt.Errorf("%w: %s answered the previous role %.16q", ErrUnsupportedServer, host, string(*w.PreviousRole))
		}
	}
	if w.Access != nil {
		access, err := accessOf(host, id, *w.Access)
		if err != nil {
			return nil, err
		}
		out.Access = access
	}
	return out, nil
}

// SetAccess gives a user or a group a role on the project t names, or
// changes the role it has. It needs Owner on the project, or a server
// admin. Giving the role the subject has changes nothing and says so
// (AccessWrite.Changed). The answer holds the project's access after the
// write.
//
// Before it asks the server it refuses, with an *AccessError for
// ErrInvalidParameter, a kind that is not user or group, a subject ID that
// is not a UUID and a role that is not one of the three. It returns the
// errors of ListAccess, and an *AccessError for ErrLastOwner when the
// write would lower the project's last owner and for ErrAccessNotFound
// when the server has no such user or group (SubjectKind is then set).
func (s *Service) SetAccess(ctx context.Context, t AccessTarget, kind SubjectKind, subjectID string, role Role) (*AccessWrite, error) {
	subjectID, err := checkSubject(kind, subjectID)
	if err != nil {
		return nil, err
	}
	if !role.Valid() {
		return nil, badParameter("role", string(role), "the role is owner, edit or view")
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.accessProject(ctx, c, t)
	if err != nil {
		return nil, err
	}
	resp, err := c.api.SetAccessWithResponse(ctx, id, serverapi.SubjectKind(kind), subjectID, serverapi.SetAccessRequest{Role: serverapi.Role(role)})
	w, err := decoded(c, resp, err, func() *serverapi.AccessWriteResult { return resp.JSON200 })
	if err != nil {
		return nil, accessError(c, err, id)
	}
	if w.Share == nil {
		return nil, fmt.Errorf("%w: %s answered a write of the access of %s %s with no share", ErrUnsupportedServer, c.host, kind, subjectID)
	}
	share, err := shareOf(c.host, *w.Share)
	if err != nil {
		return nil, err
	}
	if share.Subject.Kind != kind || share.Subject.ID != subjectID || share.Role != role {
		return nil, fmt.Errorf("%w: %s answered a write of the access of %s %s with another share", ErrUnsupportedServer, c.host, kind, subjectID)
	}
	out, err := accessWriteOf(c.host, id, *w)
	if err != nil {
		return nil, err
	}
	// A role on a project lets its holder view it: after a give or a
	// change, the signed-in user can view the project.
	if out.Access == nil {
		return nil, fmt.Errorf("%w: %s answered a write of the access of %s %s with no access list", ErrUnsupportedServer, c.host, kind, subjectID)
	}
	out.Share = share
	return out, nil
}

// RemoveAccess removes the share of a user or a group from the project t
// names. It needs Owner on the project, or a server admin, unless the
// share is the signed-in user's own. A subject with no share is no error:
// Changed is false. The answer holds the project's access after the
// write, or none (Access nil) when the signed-in user removed the share
// that let them view the project.
//
// It refuses a bad kind or subject ID as SetAccess does, and returns the
// errors of ListAccess and an *AccessError for ErrLastOwner when the share
// is the project's last owner.
func (s *Service) RemoveAccess(ctx context.Context, t AccessTarget, kind SubjectKind, subjectID string) (*AccessWrite, error) {
	subjectID, err := checkSubject(kind, subjectID)
	if err != nil {
		return nil, err
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	id, err := s.accessProject(ctx, c, t)
	if err != nil {
		return nil, err
	}
	resp, err := c.api.RemoveAccessWithResponse(ctx, id, serverapi.SubjectKind(kind), subjectID)
	w, err := decoded(c, resp, err, func() *serverapi.AccessWriteResult { return resp.JSON200 })
	if err != nil {
		return nil, accessError(c, err, id)
	}
	return accessWriteOf(c.host, id, *w)
}

// SearchUsers asks the server for a page of the users whose username holds
// req.Search, ignoring case. Any signed-in user may search. Only users who
// have signed in to the server once can be found.
//
// It returns the errors of the connection, an *AccessError for
// ErrInvalidParameter for a limit out of 0 to 500 and for a search, limit
// or cursor the server refused, ErrUnsupportedServer for an answer that is
// not the spec's, and a *ServerError for any other refusal.
func (s *Service) SearchUsers(ctx context.Context, req SearchRequest) (*UserPage, error) {
	c, params, err := s.search(ctx, req)
	if err != nil {
		return nil, err
	}
	resp, err := c.api.SearchUsersWithResponse(ctx, &serverapi.SearchUsersParams{Search: params.search, Limit: params.limit, Cursor: params.cursor})
	page, err := decoded(c, resp, err, func() *serverapi.UserList { return resp.JSON200 })
	if err != nil {
		return nil, accessError(c, err, "")
	}
	if page.Users == nil {
		return nil, fmt.Errorf("%w: %s answered a user search with no list", ErrUnsupportedServer, c.host)
	}
	out := &UserPage{Users: make([]UserRef, 0, len(page.Users)), NextCursor: page.NextCursor}
	for _, u := range page.Users {
		if err := checkName(c.host, "user", u.ID, u.Username, maxUsernameBytes, false); err != nil {
			return nil, err
		}
		out.Users = append(out.Users, UserRef{ID: u.ID, Username: u.Username})
	}
	return out, nil
}

// SearchGroups asks the server for a page of the groups whose name holds
// req.Search, ignoring case, as SearchUsers does for users. Only groups
// that some token has listed can be found.
func (s *Service) SearchGroups(ctx context.Context, req SearchRequest) (*GroupPage, error) {
	c, params, err := s.search(ctx, req)
	if err != nil {
		return nil, err
	}
	resp, err := c.api.SearchGroupsWithResponse(ctx, &serverapi.SearchGroupsParams{Search: params.search, Limit: params.limit, Cursor: params.cursor})
	page, err := decoded(c, resp, err, func() *serverapi.GroupList { return resp.JSON200 })
	if err != nil {
		return nil, accessError(c, err, "")
	}
	if page.Groups == nil {
		return nil, fmt.Errorf("%w: %s answered a group search with no list", ErrUnsupportedServer, c.host)
	}
	out := &GroupPage{Groups: make([]GroupRef, 0, len(page.Groups)), NextCursor: page.NextCursor}
	for _, g := range page.Groups {
		if err := checkName(c.host, "group", g.ID, g.Name, maxGroupNameBytes, false); err != nil {
			return nil, err
		}
		out.Groups = append(out.Groups, GroupRef{ID: g.ID, Name: g.Name})
	}
	return out, nil
}

// searchParams are the parameters of a search, nil for those not given.
type searchParams struct {
	search *serverapi.Search
	limit  *serverapi.Limit
	cursor *serverapi.Cursor
}

// search checks req and returns the client for the stored connection and
// the parameters to send.
func (s *Service) search(ctx context.Context, req SearchRequest) (*apiClient, searchParams, error) {
	var p searchParams
	if req.Limit < 0 || req.Limit > pageLimit {
		return nil, p, badParameter("limit", fmt.Sprint(req.Limit), fmt.Sprintf("a page holds 1 to %d entries", pageLimit))
	}
	if req.Search != "" {
		p.search = &req.Search
	}
	if req.Limit > 0 {
		p.limit = &req.Limit
	}
	if req.Cursor != "" {
		p.cursor = &req.Cursor
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, p, err
	}
	return c, p, nil
}

// maxGroupNameBytes bounds a group's name in an answer: the server keeps
// names of at most 1024 characters, four bytes each at most.
const maxGroupNameBytes = 4 << 10

// checkName checks a user or a group of an answer: its ID is a UUID, and
// its name text the server can store, at most max bytes, and not empty
// unless noName. Any other is a server this client cannot use. A share, an
// owner and who gave a share may name a user or a group the server no
// longer has: the server then sends its ID with no name.
func checkName(host, kind, id, name string, max int, noName bool) error {
	switch _, err := uuid.Parse(id); {
	case err != nil:
		return fmt.Errorf("%w: %s answered a %s whose ID %.64q is not a UUID", ErrUnsupportedServer, host, kind, id)
	case name == "" && !noName:
		return fmt.Errorf("%w: %s answered a %s with no name", ErrUnsupportedServer, host, kind)
	case len(name) > max:
		return fmt.Errorf("%w: %s answered a %s name of %d bytes, more than %d", ErrUnsupportedServer, host, kind, len(name), max)
	case !storableText(name):
		return fmt.Errorf("%w: %s answered a %s name that is not valid UTF-8 text, or holds a NUL character", ErrUnsupportedServer, host, kind)
	}
	return nil
}

// subjectOf checks a subject of an answer, a share's or an owner's, and
// returns it with its ID in its canonical form. Its name is empty for a
// user or a group the server no longer has.
func subjectOf(host string, s serverapi.Subject) (Subject, error) {
	kind := SubjectKind(s.Kind)
	if !kind.Valid() {
		return Subject{}, fmt.Errorf("%w: %s answered a subject of the kind %.16q", ErrUnsupportedServer, host, string(s.Kind))
	}
	max := maxUsernameBytes
	if kind == SubjectGroup {
		max = maxGroupNameBytes
	}
	if err := checkName(host, string(kind), s.ID, s.Name, max, true); err != nil {
		return Subject{}, err
	}
	return Subject{Kind: kind, ID: uuid.MustParse(s.ID).String(), Name: s.Name}, nil
}

// shareOf checks a share of an answer and returns it.
func shareOf(host string, sh serverapi.Share) (Share, error) {
	subject, err := subjectOf(host, sh.Subject)
	if err != nil {
		return Share{}, err
	}
	role := Role(sh.Role)
	if !role.Valid() {
		return Share{}, fmt.Errorf("%w: %s answered a share with the role %.16q", ErrUnsupportedServer, host, string(sh.Role))
	}
	if err := checkName(host, "user", sh.GivenBy.ID, sh.GivenBy.Username, maxUsernameBytes, true); err != nil {
		return Share{}, err
	}
	if sh.GivenAt.IsZero() {
		return Share{}, fmt.Errorf("%w: %s answered a share with no time", ErrUnsupportedServer, host)
	}
	return Share{
		Subject: subject,
		Role:    role,
		GivenBy: UserRef{ID: sh.GivenBy.ID, Username: sh.GivenBy.Username},
		GivenAt: sh.GivenAt.UTC(),
	}, nil
}
