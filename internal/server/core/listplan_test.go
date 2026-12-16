package core_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// listQueries returns, with its arguments written in, the statement that
// reads the rows of each paged list: the projects, the tags, the
// publication records, the audit log, and the users and the groups of a
// search, each for a first page and for the page after it.
func listQueries(t *testing.T, svc *core.Service, db *gorm.DB) map[string]string {
	t.Helper()
	ctx := context.Background()
	admin := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
	ada := coretest.AddUser(t, db, "ada")
	projects := make([]core.Project, 40)
	for i := range projects {
		projects[i] = core.Project{ID: uuid.New(), CreatedBy: ada.ID, Name: fmt.Sprintf("p%03d", i)}
	}
	if err := db.Create(&projects).Error; err != nil {
		t.Fatal(err)
	}
	p := projects[0]
	v := coretest.AddVersions(t, db, p, ada, 1, nil)[0]
	var (
		tags    []core.ProjectTag
		records []core.ProjectPublication
		entries []core.AuditEntry
	)
	at := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 40 {
		tags = append(tags, core.ProjectTag{ProjectID: p.ID, Name: fmt.Sprintf("t%03d", i), VersionID: v.ID, UpdatedBy: ada.ID, UpdatedAt: at})
		records = append(records, core.ProjectPublication{ProjectID: p.ID, Host: "ghcr.io", Repository: "acme/demo", Tag: fmt.Sprintf("t%03d", i),
			VersionID: v.ID, Digest: "sha256:1", ReportedBy: ada.ID, ReportedAt: at})
		entries = append(entries, core.AuditEntry{ID: uuid.New(), At: at.Add(time.Duration(i) * time.Second), ActorID: ada.ID,
			Action: string(core.ActionProjectDelete), TargetKind: core.TargetProject, TargetID: p.ID.String()})
	}
	var (
		users  []core.User
		groups []core.Group
	)
	for i := range 40 {
		users = append(users, core.User{ID: uuid.New(), Username: fmt.Sprintf("u%03d", i)})
		groups = append(groups, core.Group{ID: uuid.New(), Name: fmt.Sprintf("g%03d", i)})
	}
	for _, rows := range []any{&tags, &records, &entries, &users, &groups} {
		if err := db.Create(rows).Error; err != nil {
			t.Fatal(err)
		}
	}

	var name string
	out := map[string]string{}
	capture := func(g *gorm.DB) {
		sql := g.Statement.SQL.String()
		if name != "" && strings.Contains(sql, "ORDER BY") && strings.Contains(sql, "LIMIT") {
			out[name] = g.Dialector.Explain(sql, g.Statement.Vars...)
		}
	}
	if err := db.Callback().Row().After("gorm:row").Register("test:list-queries", capture); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Callback().Row().Remove("test:list-queries") }()

	limit := coretest.IntPtr(5)
	for _, list := range []struct {
		name string
		read func(req core.PageRequest) (string, error)
	}{
		{"projects", func(req core.PageRequest) (string, error) {
			page, err := svc.ListProjects(ctx, admin, req)
			return page.NextCursor, err
		}},
		{"tags", func(req core.PageRequest) (string, error) {
			page, err := svc.ListTags(ctx, admin, p.ID, req)
			return page.NextCursor, err
		}},
		{"publications", func(req core.PageRequest) (string, error) {
			page, err := svc.ListPublications(ctx, admin, p.ID, req)
			return page.NextCursor, err
		}},
		{"audit log", func(req core.PageRequest) (string, error) {
			page, err := svc.AuditLog(ctx, admin, req)
			return page.NextCursor, err
		}},
		// A search with no text is a list of every user or group.
		{"users", func(req core.PageRequest) (string, error) {
			page, err := svc.SearchUsers(ctx, admin, core.SearchRequest{Page: req})
			return page.NextCursor, err
		}},
		{"groups", func(req core.PageRequest) (string, error) {
			page, err := svc.SearchGroups(ctx, admin, core.SearchRequest{Page: req})
			return page.NextCursor, err
		}},
	} {
		name = list.name
		cursor, err := list.read(core.PageRequest{Limit: limit})
		if err != nil || cursor == "" {
			t.Fatalf("%s: %v, cursor %q", list.name, err, cursor)
		}
		name = list.name + ", next page"
		if _, err := list.read(core.PageRequest{Limit: limit, Cursor: cursor}); err != nil {
			t.Fatalf("%s, next page: %v", list.name, err)
		}
		name = ""
	}
	if len(out) != 12 {
		t.Fatalf("captured %d list statements, want 12: %v", len(out), out)
	}
	return out
}

// TestListsReadAnIndexInOrder checks the plan of each paged list: an index
// gives the rows in the list's order, so a page reads its rows and sorts
// none of the others, and a next page starts in the index at its cursor.
// On Postgres the lists order byte by byte (COLLATE "C"), which only the
// indexes Migrate adds there answer. Sequential scans, bitmap scans and
// sorts are turned off, so the planner reads an index in order whenever
// one can give the order, as it would for a table with many rows.
func TestListsReadAnIndexInOrder(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		for name, sql := range listQueries(t, svc, db) {
			plan := explain(t, d, db, sql)
			text := strings.Join(plan, "\n")
			if d.Options.Driver == core.DriverSQLite {
				// The audit log sorts only the entries of one time by ID:
				// "RIGHT PART OF ORDER BY".
				if strings.Contains(text, "TEMP B-TREE FOR ORDER BY") || !strings.Contains(text, "USING INDEX") ||
					(strings.HasSuffix(name, "next page") && !strings.ContainsAny(plan[0], "<>")) {
					t.Errorf("%s:\n%s\n%s", name, sql, text)
				}
				continue
			}
			want := map[string]string{
				"projects": "idx_projects_name_c", "tags": "idx_project_tags_name_c",
				"publications": "idx_project_publications_ref_c", "audit log": "idx_audit_entries_at",
				"users": "idx_users_username_c", "groups": "idx_groups_name_c",
			}[strings.TrimSuffix(name, ", next page")]
			sorted := strings.Contains(text, "Sort Key") && !strings.Contains(text, "Presorted Key: audit_entries.at")
			// A next page starts at its cursor in the index, not with a
			// filter on the rows before it. The audit log's index has the
			// time only: it starts at the cursor's time, and filters the
			// entries of that time by ID.
			bound := "Index Cond: ("
			if strings.HasPrefix(name, "audit log") {
				bound = "Index Cond: (at <= "
			} else if strings.Contains(text, "Filter:") {
				bound = "no filter"
			}
			unbounded := strings.HasSuffix(name, "next page") && !strings.Contains(text, bound)
			if sorted || unbounded || !strings.Contains(text, "Index Scan using "+want) && !strings.Contains(text, "Index Scan Backward using "+want) {
				t.Errorf("%s does not read %s in order:\n%s\n%s", name, want, sql, text)
			}
		}
	})
}

// explain returns the plan of sql, a line a step.
func explain(t *testing.T, d coretest.Database, db *gorm.DB, sql string) []string {
	t.Helper()
	var plan []string
	err := db.Transaction(func(tx *gorm.DB) error {
		if d.Options.Driver == core.DriverPostgres {
			for _, off := range []string{"enable_seqscan", "enable_bitmapscan", "enable_sort"} {
				if err := tx.Exec("SET LOCAL " + off + " = off").Error; err != nil {
					return err
				}
			}
			return tx.Raw("EXPLAIN " + sql).Scan(&plan).Error
		}
		var rows []struct {
			ID, Parent, Notused int
			Detail              string
		}
		if err := tx.Raw("EXPLAIN QUERY PLAN " + sql).Scan(&rows).Error; err != nil {
			return err
		}
		for _, r := range rows {
			plan = append(plan, r.Detail)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("explaining %s: %v", sql, err)
	}
	return plan
}
