package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Access to a project, as https://github.com/nebari-dev/nebi/issues/742
// specifies it ("Sharing on the server"): who has which role (ListAccess),
// giving or changing a role (SetAccess), removing it (RemoveAccess), and
// finding a user or a group to give one to (SearchUsers, SearchGroups).
// Each takes the caller and checks the role itself.

// Subject is a user or a group as a share names it.
type Subject struct {
	// Kind is SubjectUser or SubjectGroup.
	Kind string `json:"kind"`
	// ID is the user's or the group's ID.
	ID uuid.UUID `json:"id"`
	// Name is the user's username or the group's name.
	Name string `json:"name"`
}

// userSubject is the user as a Subject.
func userSubject(u User) Subject {
	return Subject{Kind: SubjectUser, ID: u.ID, Name: u.Username}
}

// validSubjectKind says whether kind is SubjectUser or SubjectGroup.
func validSubjectKind(kind string) bool {
	return kind == SubjectUser || kind == SubjectGroup
}

// Share is one share of a project, as ListAccess returns it.
type Share struct {
	Subject Subject
	Role    Role
	// GivenBy is the user who gave the share its role, and GivenAt when.
	GivenBy UserRef
	GivenAt time.Time
}

// AccessWrite is the answer to SetAccess and RemoveAccess.
type AccessWrite struct {
	// Share is the share as it is after a SetAccess. RemoveAccess leaves
	// it zero.
	Share Share
	// Changed is false when the write changed nothing: SetAccess of the
	// role the subject already had, or RemoveAccess of a subject with no
	// share.
	Changed bool
	// PreviousRole is the role the subject had before the write: "" when
	// it had no share, and the role itself when a SetAccess changed
	// nothing.
	PreviousRole Role
	// Access is the project's access as ListAccess returns it to the
	// caller, read in the write's transaction, so it holds the write. Nil
	// when the caller can no longer view the project: the share they
	// removed was what let them.
	Access *AccessList
}

// accessAfter is the project's access for the caller inside a write's
// transaction, or nil when the caller can no longer view the project.
func accessAfter(db *gorm.DB, caller Caller, projectID uuid.UUID) (*AccessList, error) {
	_, role, err := authorize(db, caller, projectID, RoleView)
	if errors.Is(err, ErrForbidden) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	shares, err := scanShares(shareQuery(db, projectID))
	if err != nil {
		return nil, err
	}
	return &AccessList{Role: role, Shares: shares}, nil
}

// subjectName is the name of a share's subject: the user's username or
// the group's name, from the joins of subjectsOfShares.
const subjectName = `COALESCE(users.username, "groups".name, '')`

// subjectColumns are the columns of a share's subject, for a subjectRow.
const subjectColumns = "project_shares.subject_kind, project_shares.subject_id, " + subjectName + " AS subject_name"

// subjectsOfShares reads project_shares with the user or the group each
// share is given to.
func subjectsOfShares(db *gorm.DB) *gorm.DB {
	return db.Table("project_shares").
		Joins("LEFT JOIN users ON project_shares.subject_kind = ? AND users.id = project_shares.subject_id", SubjectUser).
		Joins(`LEFT JOIN "groups" ON project_shares.subject_kind = ? AND "groups".id = project_shares.subject_id`, SubjectGroup)
}

// subjectOrder orders shares by subject: users first, then groups, each
// by name, byte by byte, and then by ID.
func subjectOrder(db *gorm.DB) string {
	return "project_shares.subject_kind DESC, " + byteSort(db, subjectName) + ", project_shares.subject_id"
}

// subjectRow is the subject of a share, as subjectColumns read it.
type subjectRow struct {
	SubjectKind string
	SubjectID   uuid.UUID
	SubjectName string
}

func (r subjectRow) subject() Subject {
	return Subject{Kind: r.SubjectKind, ID: r.SubjectID, Name: r.SubjectName}
}

// shareRow is a share as ListAccess reads it.
type shareRow struct {
	Subject         subjectRow `gorm:"embedded"`
	Role            Role
	GivenBy         uuid.UUID
	GivenByUsername string
	GivenAt         time.Time
}

func (r shareRow) share() Share {
	return Share{
		Subject: r.Subject.subject(),
		Role:    r.Role,
		GivenBy: UserRef{ID: r.GivenBy, Username: r.GivenByUsername},
		GivenAt: r.GivenAt.UTC(),
	}
}

// shareQuery reads the shares of a project with their subjects and who
// gave each, users first, then groups, each by name.
func shareQuery(db *gorm.DB, projectID uuid.UUID) *gorm.DB {
	return subjectsOfShares(db).
		Select(subjectColumns+", project_shares.role, project_shares.given_by, project_shares.given_at, givers.username AS given_by_username").
		Joins("LEFT JOIN users AS givers ON givers.id = project_shares.given_by").
		Where("project_shares.project_id = ?", projectID).
		Order(subjectOrder(db))
}

func scanShares(q *gorm.DB) ([]Share, error) {
	var rows []shareRow
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Share, len(rows))
	for i, r := range rows {
		out[i] = r.share()
	}
	return out, nil
}

// AccessList is the answer to ListAccess.
type AccessList struct {
	// Role is the caller's role on the project, as GetProject gives it:
	// RoleOwner for an admin. Only RoleOwner can change access.
	Role Role
	// Shares are the project's shares.
	Shares []Share
}

// ListAccess returns every share of the project: its subject, its role,
// who gave it and when, users first, then groups, each by name, byte by
// byte, with the caller's own role, so a client knows whether the caller
// can change them. It needs Can view (assumption 15 of
// https://github.com/nebari-dev/nebi/issues/742): ErrNotFound when no
// project has that ID, ErrForbidden when the caller cannot view it. A
// group is one entry: its members are not listed (assumption 17). It is
// not paged: a project has few shares. It reads one snapshot, so the
// check, the role and the shares agree.
func (s *Service) ListAccess(ctx context.Context, caller Caller, projectID uuid.UUID) (*AccessList, error) {
	var out AccessList
	err := s.snapshot(ctx, func(db *gorm.DB) error {
		_, role, err := authorize(db, caller, projectID, RoleView)
		if err != nil {
			return err
		}
		out.Role = role
		out.Shares, err = scanShares(shareQuery(db, projectID))
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// SetAccess gives a user or a group a role on the project, or changes the
// role it has. It needs Owner, or an admin: ErrNotFound when no project
// has that ID, ErrForbidden for anyone else, Can edit included
// (assumption 36 of https://github.com/nebari-dev/nebi/issues/742). Then
// it refuses a kind that is not "user" or "group" (an
// *InvalidParameterError for "kind"), a role that is not one of the three
// (an *InvalidFieldError for "role"), and a subject the server has not
// seen (a *SubjectNotFoundError, which is an ErrNotFound). Each role can
// go to a user or a group, Owner included.
//
// Giving the role the subject has writes nothing. Lowering the project's
// last share with Owner is ErrLastOwner. Otherwise it writes the share,
// with the caller as who gave it and the server's clock as when, and
// share.give or share.change, in one transaction with the last-owner
// check.
//
// Every write to a project's shares locks the project's row first (see
// lockForShares), so two of them run one after the other, and the
// last-owner check counts what the other committed. The answer holds the
// project's access after the write (see AccessWrite.Access).
func (s *Service) SetAccess(ctx context.Context, caller Caller, projectID uuid.UUID, kind string, subjectID uuid.UUID, role Role) (*AccessWrite, error) {
	var out *AccessWrite
	err := s.transactRetrying(ctx, func(t tx) error {
		if err := lockForShares(t, projectID); err != nil {
			return err
		}
		p, _, err := authorize(t.DB, caller, projectID, RoleOwner)
		if err != nil {
			return err
		}
		if !validSubjectKind(kind) {
			return invalidParameter("kind", kind, "a share is given to a user or a group")
		}
		if !role.Valid() {
			return invalidField("role", "the role is owner, edit or view")
		}
		subject, err := findSubject(t.DB, kind, subjectID)
		if err != nil {
			return err
		}
		cur, err := readShare(t.DB, p.ID, kind, subjectID)
		if err != nil {
			return err
		}
		var previous Role
		if cur != nil {
			previous = cur.Role
		}
		if previous == role {
			sh, err := readAccessShare(t.DB, p.ID, kind, subjectID)
			if err != nil {
				return err
			}
			access, err := accessAfter(t.DB, caller, p.ID)
			out = &AccessWrite{Share: sh, PreviousRole: previous, Access: access}
			return err
		}
		if previous == RoleOwner {
			if err := keepAnOwner(t.DB, p.ID, kind, subjectID); err != nil {
				return err
			}
		}
		var now time.Time
		action := ActionShareGive
		if cur == nil {
			sh, err := createShare(t, p.ID, kind, subjectID, role, caller.User.ID)
			if err != nil {
				return err
			}
			now = sh.GivenAt
		} else {
			now = t.now()
			action = ActionShareChange
			res := t.Model(&ProjectShare{}).
				Where("project_id = ? AND subject_kind = ? AND subject_id = ? AND role = ?", p.ID, kind, subjectID, cur.Role).
				Updates(map[string]any{"role": role, "given_by": caller.User.ID, "given_at": now})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errRetry
			}
		}
		if err := writeAudit(t, caller.User.ID, action, projectTarget(*p), shareDetails(subject, previous, role)); err != nil {
			return err
		}
		access, err := accessAfter(t.DB, caller, p.ID)
		if err != nil {
			return err
		}
		out = &AccessWrite{
			Share:        Share{Subject: subject, Role: role, GivenBy: caller.User.Ref(), GivenAt: now},
			Changed:      true,
			PreviousRole: previous,
			Access:       access,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RemoveAccess removes the share of a user or a group from the project.
// Its answer's PreviousRole is the role the share had: "" when the
// subject had no share, and then nothing is written. Its Access is the
// project's access after the write, nil when the caller removed the share
// that let them view the project. It needs Owner, or an admin, unless the share is the
// caller's own (a user share with the caller's ID), which needs only Can
// view: a user can always remove their own access (assumption 16 of
// https://github.com/nebari-dev/nebi/issues/742). ErrNotFound when no
// project has that ID, ErrForbidden for anyone else, and an
// *InvalidParameterError for a kind that is not "user" or "group".
//
// Removing the project's last share with Owner is ErrLastOwner, for an
// admin too. Otherwise the share is deleted and share.remove written, in
// one transaction with the last-owner check, after the lock of
// lockForShares. Nothing else goes with the share: the versions the
// subject pushed stay (assumption 19).
func (s *Service) RemoveAccess(ctx context.Context, caller Caller, projectID uuid.UUID, kind string, subjectID uuid.UUID) (*AccessWrite, error) {
	var out *AccessWrite
	err := s.transactRetrying(ctx, func(t tx) error {
		out = nil
		if err := lockForShares(t, projectID); err != nil {
			return err
		}
		p, role, err := authorize(t.DB, caller, projectID, RoleView)
		if err != nil {
			return err
		}
		own := kind == SubjectUser && subjectID == caller.User.ID
		if role != RoleOwner && !own {
			return fmt.Errorf("project %s: role %q, need %q to remove another's access: %w", projectID, role, RoleOwner, ErrForbidden)
		}
		if !validSubjectKind(kind) {
			return invalidParameter("kind", kind, "a share is given to a user or a group")
		}
		cur, err := readShare(t.DB, p.ID, kind, subjectID)
		if err != nil {
			return err
		}
		if cur == nil {
			access, err := accessAfter(t.DB, caller, p.ID)
			out = &AccessWrite{Access: access}
			return err
		}
		if cur.Role == RoleOwner {
			if err := keepAnOwner(t.DB, p.ID, kind, subjectID); err != nil {
				return err
			}
		}
		subject, err := findSubject(t.DB, kind, subjectID)
		var missing *SubjectNotFoundError
		if errors.As(err, &missing) {
			// A share of a subject that is gone still goes; the entry
			// names it by ID.
			subject, err = Subject{Kind: kind, ID: subjectID}, nil
		}
		if err != nil {
			return err
		}
		res := t.Where("project_id = ? AND subject_kind = ? AND subject_id = ? AND role = ?", p.ID, kind, subjectID, cur.Role).Delete(&ProjectShare{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errRetry
		}
		if err := writeAudit(t, caller.User.ID, ActionShareRemove, projectTarget(*p), shareDetails(subject, cur.Role, "")); err != nil {
			return err
		}
		access, err := accessAfter(t.DB, caller, p.ID)
		if err != nil {
			return err
		}
		out = &AccessWrite{Changed: true, PreviousRole: cur.Role, Access: access}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// shareDetails are the details of a share.* entry: the subject, and the
// role it had and has, null for no share.
func shareDetails(subject Subject, old, new Role) Details {
	orNil := func(r Role) any {
		if r == "" {
			return nil
		}
		return r
	}
	return Details{
		"subject": subject,
		"role":    Change{Old: orNil(old), New: orNil(new)},
	}
}

// lockForShares locks the project's row, on Postgres, until the
// transaction ends (FOR NO KEY UPDATE), and returns ErrNotFound when no
// project has the ID. Every write to a project's shares takes it before
// its role check, so the writes to one project's shares run one after the
// other: each reads the shares as the one before committed them, which
// makes the last-owner check hold when two owners remove each other at
// the same moment. It does not wait for a write that only holds the row's
// key (authorize's FOR KEY SHARE), such as a tag write, and a push, which
// updates the row, and a delete, which locks it FOR UPDATE, run one after
// the other with it. SQLite needs no lock: its write transactions run one
// at a time (see Open).
func lockForShares(t tx, projectID uuid.UUID) error {
	q := t.DB
	if q.Dialector.Name() == string(DriverPostgres) {
		q = q.Clauses(clause.Locking{Strength: "NO KEY UPDATE"})
	}
	var locked Project
	if err := q.Select("id").Take(&locked, "id = ?", projectID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("project %s: %w", projectID, ErrNotFound)
		}
		return err
	}
	return nil
}

// keepAnOwner returns ErrLastOwner when the project has no share with
// Owner other than the subject's: removing or lowering the subject's
// share would leave the project without an owner. Every share with Owner
// counts, of a user or of a group, whoever is in the group (assumption 4
// of https://github.com/nebari-dev/nebi/issues/742).
func keepAnOwner(db *gorm.DB, projectID uuid.UUID, kind string, subjectID uuid.UUID) error {
	var n int64
	if err := db.Model(&ProjectShare{}).
		Where("project_id = ? AND role = ? AND NOT (subject_kind = ? AND subject_id = ?)", projectID, RoleOwner, kind, subjectID).
		Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("project %s: %w", projectID, ErrLastOwner)
	}
	return nil
}

// readShare reads the subject's share of the project, or nil.
func readShare(db *gorm.DB, projectID uuid.UUID, kind string, subjectID uuid.UUID) (*ProjectShare, error) {
	var sh ProjectShare
	err := db.Take(&sh, "project_id = ? AND subject_kind = ? AND subject_id = ?", projectID, kind, subjectID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sh, nil
}

// readAccessShare reads the subject's share of the project, which exists,
// as ListAccess returns it.
func readAccessShare(db *gorm.DB, projectID uuid.UUID, kind string, subjectID uuid.UUID) (Share, error) {
	rows, err := scanShares(shareQuery(db, projectID).
		Where("project_shares.subject_kind = ? AND project_shares.subject_id = ?", kind, subjectID))
	if err != nil {
		return Share{}, err
	}
	if len(rows) == 0 {
		return Share{}, errRetry
	}
	return rows[0], nil
}

// findSubject reads the user or the group, or returns a
// *SubjectNotFoundError.
func findSubject(db *gorm.DB, kind string, id uuid.UUID) (Subject, error) {
	var err error
	out := Subject{Kind: kind, ID: id}
	switch kind {
	case SubjectUser:
		var u User
		if err = db.Select("id", "username").Take(&u, "id = ?", id).Error; err == nil {
			out.Name = u.Username
		}
	case SubjectGroup:
		var g Group
		if err = db.Select("id", "name").Take(&g, "id = ?", id).Error; err == nil {
			out.Name = g.Name
		}
	default:
		return Subject{}, fmt.Errorf("core: an unknown subject kind %q", kind)
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Subject{}, &SubjectNotFoundError{Kind: kind, ID: id}
	}
	if err != nil {
		return Subject{}, err
	}
	return out, nil
}

// GroupRef is a group as a response names one: an ID and a name.
type GroupRef struct {
	ID   uuid.UUID
	Name string
}

// SearchRequest asks for a page of the users or the groups whose name
// holds Search, ignoring case as SearchUsers and SearchGroups say. An
// empty Search matches every one.
type SearchRequest struct {
	Search string
	Page   PageRequest
}

// The names of the cursors of SearchUsers and SearchGroups.
const (
	usersList  = "users"
	groupsList = "groups"
)

// SearchUsers returns a page of the users whose username holds
// req.Search, ignoring case: a username is stored in lower case
// (boundUsername), so the search is lowercased the same way, every letter
// included. In username order, byte by byte, as UserRefs with no email (assumption 8 of
// https://github.com/nebari-dev/nebi/issues/742). Any signed-in user may
// call it (assumption 38): ErrForbidden for a caller with no user. Only
// users who have signed in once exist (assumption 37).
func (s *Service) SearchUsers(ctx context.Context, caller Caller, req SearchRequest) (Page[UserRef], error) {
	var rows []UserRef
	db := s.db.WithContext(ctx)
	match := func(query *gorm.DB, search string) *gorm.DB {
		return query.Where("users.username LIKE ? ESCAPE '\\'", "%"+likeEscaper.Replace(strings.ToLower(search))+"%")
	}
	q, err := searchNames(db, caller, req, usersList, &User{}, "users.username", match, func(query *gorm.DB) error {
		var users []User
		if err := query.Select("users.id", "users.username").Scan(&users).Error; err != nil {
			return err
		}
		rows = make([]UserRef, len(users))
		for i, u := range users {
			rows[i] = u.Ref()
		}
		return nil
	})
	if err != nil {
		return Page[UserRef]{}, err
	}
	return page(q, rows, func(u UserRef) []string { return []string{u.Username} }), nil
}

// SearchGroups returns a page of the groups whose name holds req.Search,
// ignoring the case of the ASCII letters A to Z only (foldASCII): a group
// keeps the case its tokens give it, and the drivers agree only on ASCII.
// In name order, byte by byte. Any signed-in user may call it: ErrForbidden for a caller with no user. Only groups some token has
// listed exist (assumption 37 of
// https://github.com/nebari-dev/nebi/issues/742).
func (s *Service) SearchGroups(ctx context.Context, caller Caller, req SearchRequest) (Page[GroupRef], error) {
	var rows []GroupRef
	db := s.db.WithContext(ctx)
	match := func(query *gorm.DB, search string) *gorm.DB {
		return query.Where(foldASCII(query, `"groups".name`)+" LIKE ? ESCAPE '\\'", "%"+likeEscaper.Replace(asciiLower(search))+"%")
	}
	q, err := searchNames(db, caller, req, groupsList, &Group{}, `"groups".name`, match, func(query *gorm.DB) error {
		var groups []Group
		if err := query.Select(`"groups".id`, `"groups".name`).Scan(&groups).Error; err != nil {
			return err
		}
		rows = make([]GroupRef, len(groups))
		for i, g := range groups {
			rows[i] = GroupRef{ID: g.ID, Name: g.Name}
		}
		return nil
	})
	if err != nil {
		return Page[GroupRef]{}, err
	}
	return page(q, rows, func(g GroupRef) []string { return []string{g.Name} }), nil
}

// searchNames checks the caller and the request of a search of model's
// table by its unique name column, and runs read on the query of one
// page: the rows match keeps for a search that is not empty, after the
// cursor, in name order, byte by byte, with one row more than the limit.
func searchNames(db *gorm.DB, caller Caller, req SearchRequest, list string, model any, column string, match func(*gorm.DB, string) *gorm.DB, read func(*gorm.DB) error) (pageQuery, error) {
	if caller.User.ID == uuid.Nil {
		return pageQuery{}, fmt.Errorf("a search needs a signed-in user: %w", ErrForbidden)
	}
	if err := checkInputs(req.inputs()); err != nil {
		return pageQuery{}, err
	}
	q, err := parsePage(list, 1, req.Page)
	if err != nil {
		return pageQuery{}, err
	}
	name := byteSort(db, column)
	query := db.Model(model)
	if req.Search != "" {
		query = match(query, req.Search)
	}
	if q.after != nil {
		query = query.Where(name+" > ?", q.after[0])
	}
	return q, read(query.Order(name).Limit(q.limit + 1))
}

// foldASCII returns column with the ASCII letters A to Z in lower case and
// every other character as it is, on both drivers. SQLite's LOWER folds
// ASCII only, while Postgres's folds every letter its collation knows, so
// Postgres uses TRANSLATE instead: a search then finds the same names on
// both, and asciiLower folds the search the same way.
func foldASCII(db *gorm.DB, column string) string {
	if db.Dialector.Name() == string(DriverPostgres) {
		return "TRANSLATE(" + column + ", 'ABCDEFGHIJKLMNOPQRSTUVWXYZ', 'abcdefghijklmnopqrstuvwxyz')"
	}
	return "LOWER(" + column + ")"
}

// asciiLower returns s with the ASCII letters A to Z in lower case and
// every other character as it is, as foldASCII folds a column.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// likeEscaper escapes the wildcards of LIKE, with "\" as the escape.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
