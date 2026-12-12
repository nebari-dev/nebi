package server

import (
	"errors"
	"net/http"
	"reflect"
	"testing"

	"gorm.io/gorm"
)

// A tag a teammate moves between the refresh and the push is refused with
// where the server has it now: the TagConflictError names that version.
func TestPushTagRefusedNamesTheServersVersion(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.mustPush(PushRequest{ProjectID: p.ID})
	h.setTag(p, "stable", v2.ID)
	h.onPush(http.MethodPut, "/tags/stable", 1, func(*http.Request) { h.fake.setTag(serverID, "stable", v1.ID) })
	err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	h.net.onRequest(nil)
	var tc *TagConflictError
	if !errors.As(err, &tc) || len(tc.Tags) != 1 || tc.Tags[0].Name != "stable" || tc.Tags[0].VersionID != v2.ID || tc.Tags[0].ServerVersionID != v1.ID {
		t.Fatalf("push = %v (%+v), want a TagConflictError with stable on v1 on the server", err, tc)
	}
}

// A copy that no longer holds the base of a version when the push records
// the server's answer is refreshed, and the version recorded again: the
// push succeeds and the copy holds the line.
func TestPushRecordsAgainAfterTheCopyChanged(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	link := h.linkOf(p.ID)
	h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) {
		// The copy loses its line while the version is sent.
		if err := h.db.Where("link_id = ?", link.ID).Delete(&ServerVersion{}).Error; err != nil {
			t.Error(err)
		}
	})
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
		t.Fatalf("push: %v", err)
	}
	h.net.onRequest(nil)
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID}) {
		t.Fatalf("server line %v", got)
	}
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID}) {
		t.Fatalf("copy %v", got)
	}
}

// A link removed inside the transaction that records a pulled version, or
// before a pulled tag change, is ErrNotLinked, and nothing is recorded.
func TestPullWritesRequireTheLink(t *testing.T) {
	t.Parallel()

	t.Run("a version", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, v1, serverID := h.linkedProject("demo", "python >=3.12")
		s2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		h.refresh(p.ID)
		link := h.linkOf(p.ID)
		ctx := ctxT(t)
		c, err := h.svc.connected(ctx)
		if err != nil {
			t.Fatal(err)
		}
		sv := h.copyRow(link.ID, s2.ID)
		const cb = "test:remove-link"
		if err := h.db.Callback().Create().Before("gorm:create").Register(cb, func(db *gorm.DB) {
			if db.Statement.Table == "client_project_versions" {
				if err := deleteLink(db.Session(&gorm.Session{NewDB: true}), link.ID); err != nil {
					t.Error(err)
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		err = h.svc.recordPull(ctx, c, link, sv)
		if rerr := h.db.Callback().Create().Remove(cb); rerr != nil {
			t.Fatal(rerr)
		}
		mustErr(t, err, ErrNotLinked)
		if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{v1.ID}) {
			t.Fatalf("versions %v", got)
		}
	})

	t.Run("a tag", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, v1, _ := h.linkedProject("demo", "python >=3.12")
		// A tag here that the server does not have: a pull with ResetTags
		// removes it.
		h.setTag(p, "extra", v1.ID)
		link := h.linkOf(p.ID)
		ctx := ctxT(t)
		v, err := h.svc.loadView(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		changes, _ := planTags(v, func(TagSync) bool { return true })
		if len(changes) != 1 || changes[0].name != "extra" || changes[0].to != "" {
			t.Fatalf("changes %+v", changes)
		}
		if err := h.svc.Unlink(ctx, link.ID); err != nil {
			t.Fatal(err)
		}
		mustErr(t, h.svc.changeTag(ctx, link, changes[0]), ErrNotLinked)
		if got := h.tagsHere(p.ID); got["extra"] != v1.ID {
			t.Fatalf("tags here %v", got)
		}
	})
}
