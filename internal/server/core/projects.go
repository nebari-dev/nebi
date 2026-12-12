package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ProjectEntry is a project as the project list and GetProject return it
// (https://github.com/nebari-dev/nebi/issues/734, "Server endpoints").
type ProjectEntry struct {
	Project Project
	// Role is the caller's highest role on the project, from the caller's
	// own share and the shares of the caller's groups. An admin is told
	// RoleOwner.
	Role Role
	// Owners are the users who were given Owner, in username order. A
	// project always has one.
	Owners []UserRef
	// LatestVersion is the last version of the project's line, without
	// its files.
	LatestVersion VersionSummary
	// VersionCount is how many versions the line has.
	VersionCount int
}

// ListProjects returns a page of the projects the caller can view, with
// the caller's role on each, its owners, its latest version and how many
// versions it has, in name order and then ID order. A user can view a
// project when they hold a role on it, directly or through a group; an
// admin can view every project and is told RoleOwner. Nothing widens the
// list.
//
// A page is three queries, whatever its size: the visible projects
// (visibleProjects), their owners, and their latest versions with their
// counts. No file of a version is read. A project deleted while the page
// is read is left out of it, and the cursor still continues after it.
func (s *Service) ListProjects(ctx context.Context, caller Caller, req PageRequest) (Page[ProjectEntry], error) {
	db := s.db.WithContext(ctx)
	visible, err := visibleProjects(db, caller, req)
	if err != nil {
		return Page[ProjectEntry]{}, err
	}
	entries, err := projectEntries(db, visible.Items)
	if err != nil {
		return Page[ProjectEntry]{}, err
	}
	return Page[ProjectEntry]{Items: entries, NextCursor: visible.NextCursor}, nil
}

// GetProject returns one project as a list entry. It needs Can view:
// ErrNotFound when no project has that ID, ErrForbidden when the caller
// cannot view it.
func (s *Service) GetProject(ctx context.Context, caller Caller, projectID uuid.UUID) (*ProjectEntry, error) {
	db := s.db.WithContext(ctx)
	p, role, err := authorize(db, caller, projectID, RoleView)
	if err != nil {
		return nil, err
	}
	entries, err := projectEntries(db, []VisibleProject{{Project: *p, Role: role}})
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		// Deleted since authorize read it.
		return nil, fmt.Errorf("project %s: %w", projectID, ErrNotFound)
	}
	return &entries[0], nil
}

// projectEntries completes the projects with their owners, their latest
// versions and their version counts, in two queries. It does not check
// the caller: the projects come from visibleProjects or authorize.
//
// A project whose latest version is not found is left out: it was deleted
// after it was read. The owners are read before the versions, so a
// project deleted between the two reads has no latest version and is left
// out too, rather than listed with no owner. A project row with no latest
// version at all, which only a test inserts, is left out the same way.
func projectEntries(db *gorm.DB, projects []VisibleProject) ([]ProjectEntry, error) {
	out := make([]ProjectEntry, 0, len(projects))
	if len(projects) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.Project.ID
	}
	owners, err := projectOwners(db, ids)
	if err != nil {
		return nil, err
	}
	latest, err := latestVersions(db, ids)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		l, ok := latest[p.Project.ID]
		if !ok {
			continue
		}
		o := owners[p.Project.ID]
		if o == nil {
			o = []UserRef{}
		}
		out = append(out, ProjectEntry{
			Project:       p.Project,
			Role:          p.Role,
			Owners:        o,
			LatestVersion: l.Version.summary(),
			VersionCount:  l.VersionCount,
		})
	}
	return out, nil
}

// latestRow is a project's latest version, without its files, and the
// number of versions in the project's line.
type latestRow struct {
	ProjectID    uuid.UUID
	Version      versionRow `gorm:"embedded"`
	VersionCount int
}

// latestVersions returns the latest version and the version count of each
// of the projects, in one query. It reads no file: the files are left out
// of the columns, and the count reads the primary key's index.
func latestVersions(db *gorm.DB, projectIDs []uuid.UUID) (map[uuid.UUID]latestRow, error) {
	counts := db.Table("project_versions").
		Select("project_versions.project_id, COUNT(*) AS version_count").
		Where("project_versions.project_id IN ?", projectIDs).
		Group("project_versions.project_id")
	var rows []latestRow
	if err := db.Table("project_versions").
		Select(versionColumns+", project_versions.project_id, c.version_count").
		Joins("JOIN projects ON projects.id = project_versions.project_id AND projects.latest_version_id = project_versions.id").
		Joins("JOIN (?) AS c ON c.project_id = project_versions.project_id", counts).
		Joins("LEFT JOIN users ON users.id = project_versions.pushed_by").
		Where("project_versions.project_id IN ?", projectIDs).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]latestRow, len(rows))
	for _, r := range rows {
		out[r.ProjectID] = r
	}
	return out, nil
}

// DeleteProject deletes a project for good, at once
// (https://github.com/nebari-dev/nebi/issues/734, "Server model and
// rules"). It needs Owner, or an admin: ErrNotFound when no project has
// that ID, ErrForbidden for anyone else, Can edit included.
//
// In one transaction it removes the project, every version of its line,
// its tags, its publication records and every share of it with a user or
// a group, and writes project.delete, whose details say what went with
// it. If the entry cannot be written, nothing is deleted. There is no job
// and no soft delete, and the project's name is free again afterwards: a
// first push under it creates a new project with a new ID.
//
// The project's row is locked first, on Postgres, and every write to a
// project holds a lock on that row from its role check (authorize), so a
// delete and a write to the same project run one after the other: a write
// that arrives during the delete waits for it and then finds no project
// (ErrNotFound), and a delete that arrives during a write waits for it and
// then removes what it wrote.
func (s *Service) DeleteProject(ctx context.Context, caller Caller, projectID uuid.UUID) error {
	return s.transact(ctx, func(t tx) error {
		var locked Project
		if err := forUpdate(t.DB).Select("id").Take(&locked, "id = ?", projectID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("project %s: %w", projectID, ErrNotFound)
			}
			return err
		}
		p, _, err := authorize(t.DB, caller, projectID, RoleOwner)
		if err != nil {
			return err
		}
		shares, err := sharesOfProject(t.DB, p.ID)
		if err != nil {
			return err
		}
		tags, err := tagsOfProject(t.DB, p.ID)
		if err != nil {
			return err
		}
		removed := map[string]int64{}
		for _, m := range []struct {
			name  string
			model any
		}{
			{"tags", &ProjectTag{}},
			{"publications", &ProjectPublication{}},
			{"versions", &ProjectVersion{}},
			{"shares", &ProjectShare{}},
		} {
			res := t.Where("project_id = ?", p.ID).Delete(m.model)
			if res.Error != nil {
				return fmt.Errorf("deleting the %s of project %s: %w", m.name, p.ID, res.Error)
			}
			removed[m.name] = res.RowsAffected
		}
		res := t.Where("id = ?", p.ID).Delete(&Project{})
		if res.Error != nil {
			return fmt.Errorf("deleting project %s: %w", p.ID, res.Error)
		}
		if res.RowsAffected != 1 {
			return fmt.Errorf("deleting project %s: %d rows deleted", p.ID, res.RowsAffected)
		}
		owners := []deletedUser{}
		for _, sh := range shares {
			if sh.SubjectKind == SubjectUser && sh.Role == RoleOwner {
				owners = append(owners, deletedUser{ID: sh.SubjectID, Username: sh.SubjectName})
			}
		}
		return writeAudit(t, caller.User.ID, ActionProjectDelete, projectTarget(*p), Details{
			"name":              p.Name,
			"created_by":        p.CreatedBy,
			"created_at":        p.CreatedAt,
			"latest_version_id": p.LatestVersionID,
			"owners":            owners,
			"version_count":     removed["versions"],
			"tags":              tags,
			"publication_count": removed["publications"],
			"shares":            shares,
		})
	})
}

// deletedUser is a user in the details of project.delete.
type deletedUser struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
}

// deletedShare is a share in the details of project.delete: who had which
// role, by ID and by the username or group name.
type deletedShare struct {
	SubjectKind string    `json:"subject_kind"`
	SubjectID   uuid.UUID `json:"subject_id"`
	SubjectName string    `json:"subject_name"`
	Role        Role      `json:"role"`
}

// deletedTag is a tag in the details of project.delete, with the version
// it was on.
type deletedTag struct {
	Name      string `json:"name"`
	VersionID string `json:"version_id"`
}

// sharesOfProject returns every share of the project, users first and
// then groups, each by role, Owner first, and then by name.
func sharesOfProject(db *gorm.DB, projectID uuid.UUID) ([]deletedShare, error) {
	const name = `COALESCE(users.username, "groups".name, '')`
	rows := []deletedShare{}
	err := db.Table("project_shares").
		Select("project_shares.subject_kind, project_shares.subject_id, project_shares.role, "+name+" AS subject_name").
		Joins("LEFT JOIN users ON project_shares.subject_kind = ? AND users.id = project_shares.subject_id", SubjectUser).
		Joins(`LEFT JOIN "groups" ON project_shares.subject_kind = ? AND "groups".id = project_shares.subject_id`, SubjectGroup).
		Where("project_shares.project_id = ?", projectID).
		Order("project_shares.subject_kind DESC, " + roleRankSQL + " DESC, " + byteSort(db, name)).
		Scan(&rows).Error
	return rows, err
}

// tagsOfProject returns every tag of the project, in name order.
func tagsOfProject(db *gorm.DB, projectID uuid.UUID) ([]deletedTag, error) {
	rows := []deletedTag{}
	err := db.Table("project_tags").
		Select("project_tags.name, project_tags.version_id").
		Where("project_tags.project_id = ?", projectID).
		Order(byteSort(db, "project_tags.name")).
		Scan(&rows).Error
	return rows, err
}
