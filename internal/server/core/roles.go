package core

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// rank orders the roles: Owner above Can edit above Can view. An unknown
// role ranks 0, below every role.
func (r Role) rank() int {
	switch r {
	case RoleOwner:
		return 3
	case RoleEdit:
		return 2
	case RoleView:
		return 1
	}
	return 0
}

// Valid says whether r is one of the three roles.
func (r Role) Valid() bool { return r.rank() > 0 }

// roleOfRank is the role with the rank, or "" for none.
func roleOfRank(n int) Role {
	for _, r := range []Role{RoleOwner, RoleEdit, RoleView} {
		if r.rank() == n {
			return r
		}
	}
	return ""
}

// roleRankSQL is the rank of a project_shares row, as Role.rank has it.
const roleRankSQL = `CASE project_shares.role WHEN 'owner' THEN 3 WHEN 'edit' THEN 2 WHEN 'view' THEN 1 ELSE 0 END`

// sharesOfUser are the project_shares rows that apply to the user: the
// user's own and those of the groups the user is a member of.
func sharesOfUser(db *gorm.DB, userID uuid.UUID) *gorm.DB {
	return db.Table("project_shares").Where(
		"((project_shares.subject_kind = ? AND project_shares.subject_id = ?) OR "+
			"(project_shares.subject_kind = ? AND project_shares.subject_id IN (SELECT group_id FROM group_members WHERE user_id = ?)))",
		SubjectUser, userID, SubjectGroup, userID)
}

// requireAdmin is the admin check: ErrForbidden for a caller who is not an
// admin.
func requireAdmin(caller Caller) error {
	if !caller.Admin {
		return fmt.Errorf("admins only: %w", ErrForbidden)
	}
	return nil
}

// Authorize returns the project and the caller's role on it, when that
// role is need or higher. The role is the highest of the caller's own
// share and the shares of the caller's groups. An admin passes every check
// and is told RoleOwner. It returns ErrNotFound when no project has that
// ID, and ErrForbidden when the caller has no role on it or a lower one.
//
// Functions of core run the same check on their transaction with
// authorize, as the first thing they do.
func (s *Service) Authorize(ctx context.Context, caller Caller, projectID uuid.UUID, need Role) (*Project, Role, error) {
	return authorize(s.db.WithContext(ctx), caller, projectID, need)
}

// authorize is Authorize on db, which may be a transaction's (t.DB): a
// first push runs it as the first check inside the transaction of its
// conditional write.
//
// The project and the caller's role on it are read in one statement, so
// that a project deleted during the check is ErrNotFound and never
// ErrForbidden, as it could be if the role were read after the project
// and the delete committed in between: a client tells a deleted project
// from one that is no longer shared by that difference
// (https://github.com/nebari-dev/nebi/issues/734, assumption 54).
func authorize(db *gorm.DB, caller Caller, projectID uuid.UUID, need Role) (*Project, Role, error) {
	if !need.Valid() {
		return nil, "", fmt.Errorf("core: authorize for an unknown role %q", need)
	}
	var row visibleRow
	query := forKeyShare(db).Table("projects")
	if caller.Admin {
		query = query.Select(fmt.Sprintf("projects.*, %d AS role_rank", RoleOwner.rank()))
	} else {
		rank := sharesOfUser(db, caller.User.ID).
			Where("project_shares.project_id = projects.id").
			Select("COALESCE(MAX(" + roleRankSQL + "), 0)")
		query = query.Select("projects.*, (?) AS role_rank", rank)
	}
	res := query.Where("projects.id = ?", projectID).Limit(1).Scan(&row)
	if res.Error != nil {
		return nil, "", res.Error
	}
	if res.RowsAffected == 0 {
		return nil, "", fmt.Errorf("project %s: %w", projectID, ErrNotFound)
	}
	p, rank := row.Project, row.RoleRank
	role := roleOfRank(rank)
	if rank < need.rank() {
		return nil, "", fmt.Errorf("project %s: role %q, need %q: %w", projectID, role, need, ErrForbidden)
	}
	return &p, role, nil
}

// forKeyShare makes the read of a project's row in authorize hold the
// row, on Postgres, until the transaction it runs in ends (FOR KEY
// SHARE). The lock does not stop another write to the project, such as a
// push that moves its latest version, but it stops DeleteProject, which
// locks the row FOR UPDATE: a delete waits for a write to the project
// that has passed its role check, and a write waits for a delete and then
// finds no row.
//
// Only a check in a transaction locks: a read outside one, such as
// GetProject, takes no lock, which on Postgres would write to the row's
// page at every read, and does not wait for a delete. Nor does a check in
// a read-only transaction (Service.snapshot), where Postgres refuses the
// lock and which writes nothing. SQLite needs no lock: its write
// transactions run one at a time (see Open).
func forKeyShare(db *gorm.DB) *gorm.DB {
	_, inTx := db.Statement.ConnPool.(gorm.TxCommitter)
	_, readOnly := db.Get(inSnapshot)
	if inTx && !readOnly && db.Dialector.Name() == string(DriverPostgres) {
		return db.Clauses(clause.Locking{Strength: "KEY SHARE"})
	}
	return db
}

// VisibleProject is a project a caller can view, with the caller's role on
// it.
type VisibleProject struct {
	Project Project
	Role    Role
}

// projectsList names the cursors of VisibleProjects.
const projectsList = "projects"

// VisibleProjects returns a page of the projects the caller can view, with
// the caller's role on each, in name order and then ID order. For an
// admin it is every project, with RoleOwner. It is one query.
// ListProjects adds each project's owners, latest version and version
// count to it.
func (s *Service) VisibleProjects(ctx context.Context, caller Caller, req PageRequest) (Page[VisibleProject], error) {
	return visibleProjects(s.db.WithContext(ctx), caller, req)
}

// visibleRow is a row of the visible-projects query.
type visibleRow struct {
	Project  `gorm:"embedded"`
	RoleRank int
}

func visibleProjects(db *gorm.DB, caller Caller, req PageRequest) (Page[VisibleProject], error) {
	q, err := parsePage(projectsList, 2, req)
	if err != nil {
		return Page[VisibleProject]{}, err
	}
	name, id := byteSort(db, "projects.name"), byteSort(db, "projects.id")
	query := db.Model(&Project{})
	if caller.Admin {
		// A constant, not a parameter: Postgres would take a parameter
		// here for text.
		query = query.Select(fmt.Sprintf("projects.*, %d AS role_rank", RoleOwner.rank()))
	} else {
		ranks := sharesOfUser(db, caller.User.ID).
			Select("project_shares.project_id, MAX(" + roleRankSQL + ") AS role_rank").
			Group("project_shares.project_id")
		query = query.Select("projects.*, r.role_rank").
			Joins("JOIN (?) AS r ON r.project_id = projects.id AND r.role_rank > 0", ranks)
	}
	if q.after != nil {
		afterID, err := uuid.Parse(q.after[1])
		if err != nil {
			return Page[VisibleProject]{}, q.invalidCursor()
		}
		// A row comparison, which an index on the columns in order
		// answers as a range (see postgresIndexes).
		query = query.Where("("+name+", "+id+") > (?, ?)", q.after[0], afterID.String())
	}
	var rows []visibleRow
	if err := query.Order(name + ", " + id).Limit(q.limit + 1).Scan(&rows).Error; err != nil {
		return Page[VisibleProject]{}, err
	}
	out := make([]VisibleProject, len(rows))
	for i, r := range rows {
		out[i] = VisibleProject{Project: r.Project, Role: roleOfRank(r.RoleRank)}
	}
	return page(q, out, func(p VisibleProject) []string {
		return []string{p.Project.Name, p.Project.ID.String()}
	}), nil
}

// byteSort is the text column as an expression that sorts and compares
// byte by byte, as Go compares strings, on both drivers. SQLite does so
// already; Postgres would use the database's collation. A keyed read
// compares and orders with the same expression, which on Postgres an
// index of postgresIndexes answers.
func byteSort(db *gorm.DB, column string) string {
	if db.Dialector.Name() == string(DriverPostgres) {
		return column + ` COLLATE "C"`
	}
	return column
}

// projectOwners returns, for each of the projects, the users who were
// given Owner on it, in username order. A project with no owner has no
// entry. It does not check the caller: it is for a function that has
// already checked the projects, such as ListProjects over
// visibleProjects.
func projectOwners(db *gorm.DB, projectIDs []uuid.UUID) (map[uuid.UUID][]UserRef, error) {
	out := map[uuid.UUID][]UserRef{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ProjectID uuid.UUID
		ID        uuid.UUID
		Username  string
	}
	if err := db.Table("project_shares").
		Select("project_shares.project_id, users.id, users.username").
		Joins("JOIN users ON users.id = project_shares.subject_id").
		Where("project_shares.subject_kind = ? AND project_shares.role = ? AND project_shares.project_id IN ?", SubjectUser, RoleOwner, projectIDs).
		Order(byteSort(db, "users.username")).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ProjectID] = append(out[r.ProjectID], UserRef{ID: r.ID, Username: r.Username})
	}
	return out, nil
}

// createShare gives a user or a group a role on a project, in t. A first
// push calls it to give the pusher Owner in the transaction that creates
// the project. It writes no audit entry: the action of the function that
// calls it records the share (project.create for the first push; the
// sharing issue adds its share.* actions). It returns ErrGroupOwner for a
// group share with Owner, which the database refuses too.
func createShare(t tx, projectID uuid.UUID, kind string, subjectID uuid.UUID, role Role, by uuid.UUID) (ProjectShare, error) {
	if !role.Valid() {
		return ProjectShare{}, fmt.Errorf("core: a share with the unknown role %q", role)
	}
	switch kind {
	case SubjectUser:
	case SubjectGroup:
		if role == RoleOwner {
			return ProjectShare{}, ErrGroupOwner
		}
	default:
		return ProjectShare{}, fmt.Errorf("core: a share with the unknown subject kind %q", kind)
	}
	sh := ProjectShare{ProjectID: projectID, SubjectKind: kind, SubjectID: subjectID, Role: role, CreatedBy: by}
	if err := t.Create(&sh).Error; err != nil {
		return ProjectShare{}, err
	}
	return sh, nil
}
