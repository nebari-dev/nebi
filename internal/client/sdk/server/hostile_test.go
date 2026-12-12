package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// TestRefreshRefusesWhatTheSpecRulesOut: a server that lists a tag or a
// publication record the spec rules out, or a version whose ID, base or
// content hash is malformed, fails the refresh with ErrUnsupportedServer,
// and the copy is not changed: no tag named "latest" is stored, and no
// SyncedVersionID names a version that is not on the server.
func TestRefreshRefusesWhatTheSpecRulesOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(h *linkHarness, p *local.Project, serverID, v1 string)
	}{
		{"a tag named latest", func(h *linkHarness, _ *local.Project, serverID, v1 string) {
			h.fake.setTag(serverID, "latest", v1)
		}},
		{"a tag named Latest", func(h *linkHarness, _ *local.Project, serverID, v1 string) {
			h.fake.setTag(serverID, "Latest", v1)
		}},
		{"a tag with a sha- prefix", func(h *linkHarness, _ *local.Project, serverID, v1 string) {
			h.fake.setTag(serverID, "sha-0123", v1)
		}},
		{"a tag name outside the grammar", func(h *linkHarness, _ *local.Project, serverID, v1 string) {
			h.fake.setTag(serverID, ".hidden", v1)
		}},
		{"a tag on a version that is only here", func(h *linkHarness, p *local.Project, serverID, _ string) {
			v2 := h.createVersion(p, "numpy >=2")
			if _, err := h.local.SetTag(ctxT(h.t), local.SetTagRequest{ProjectID: p.ID, Name: "exp", VersionID: v2.ID}); err != nil {
				h.t.Fatal(err)
			}
			h.fake.setTag(serverID, "exp", v2.ID)
		}},
		{"a record on a version that is not in the line", func(h *linkHarness, p *local.Project, serverID, _ string) {
			v2 := h.createVersion(p, "numpy >=2")
			h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "2", Digest: "sha256:2"}, v2.ID)
		}},
		{"a record with no digest", func(h *linkHarness, _ *local.Project, serverID, v1 string) {
			h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "1"}, v1)
		}},
		{"a record with no host", func(h *linkHarness, _ *local.Project, serverID, v1 string) {
			h.fake.setPublication(serverID, apigen.PublicationReference{Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}, v1)
		}},
		{"a version ID that is not 64 hex", func(h *linkHarness, _ *local.Project, serverID, _ string) {
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			h.tamperList(func(v *apigen.Version) { v.ID = strings.ToUpper(v.ID) })
		}},
		{"a base that is not a version ID", func(h *linkHarness, _ *local.Project, serverID, _ string) {
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			h.tamperList(func(v *apigen.Version) {
				if v.BaseVersionID != nil {
					b := "latest"
					v.BaseVersionID = &b
				}
			})
		}},
		{"a malformed content hash", func(h *linkHarness, _ *local.Project, serverID, _ string) {
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			h.tamperList(func(v *apigen.Version) { v.ContentHash = "md5-0" })
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, v1, serverID := h.linkedProject("demo")
			link := h.sync(p.ID).Link
			before := h.snapshot(link.ID)
			tc.setup(h, p, serverID, v1.ID)
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			mustErr(t, err, ErrUnsupportedServer)
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the copy changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// tamperList makes the fake server's version lists answer with each
// version changed by f.
func (h *linkHarness) tamperList(f func(v *apigen.Version)) {
	h.ts.stub.ListVersionsFunc = func(ctx context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
		out, err := h.fake.listVersions(ctx, req)
		if list, ok := out.(apigen.ListVersions200JSONResponse); ok {
			for i := range list.Versions {
				f(&list.Versions[i])
			}
		}
		return out, err
	}
}

// TestRefreshTagOnVersionPushedDuringTheRead: a version pushed and tagged
// while a refresh reads the server is in the line the refresh reads after
// the tags, so the tag is recorded on it.
func TestRefreshTagOnVersionPushedDuringTheRead(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _, serverID := h.linkedProject("demo")
	var v2 fakeVersion
	h.ts.stub.ListTagsFunc = func(ctx context.Context, req apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
		if v2.ID == "" {
			v2 = h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			h.fake.setTag(serverID, "stable", v2.ID)
		}
		return h.fake.listTags(ctx, req)
	}
	ps := h.refresh(p.ID)
	if got := tagsOf(ps); !equal(got, []string{tagLine("stable", TagChangedOnServer, "", v2.ID)}) {
		t.Fatalf("tags: %v", got)
	}
}

// TestRefreshComparesKnownVersions: a server version with the ID of a
// version on this machine, or of one in the copy, and another author,
// creation time or content hash is ErrVersionRejected, and the copy is not
// changed.
func TestRefreshComparesKnownVersions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		tamper func(v *apigen.Version)
	}{
		{"author", func(v *apigen.Version) { v.Author = "mallory" }},
		{"creation time", func(v *apigen.Version) { v.CreatedAt = v.CreatedAt.Add(time.Second) }},
		{"content hash", func(v *apigen.Version) { v.ContentHash = "sha-000000000000" }},
	} {
		t.Run("a version here with another "+tc.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, v1 := h.createProject("demo")
			serverID := h.fake.addProject("demo")
			h.push(serverID, v1)
			link := h.linkOnly(p, serverID)
			h.tamperList(func(v *apigen.Version) {
				if v.ID == v1.ID {
					tc.tamper(v)
				}
			})
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			mustErr(t, err, ErrVersionRejected)
			if got := h.copyIDs(link.ID); len(got) != 0 {
				t.Fatalf("copy: %v", got)
			}
		})
	}
	t.Run("a version of the copy with another author", func(t *testing.T) {
		t.Parallel()
		h := newLinkHarness(t)
		p, v1, serverID := h.linkedProject("demo")
		v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		link := h.refresh(p.ID).Link
		before := h.snapshot(link.ID)
		row := copyRowOf(v2)
		row.Author = "mallory"
		err := h.db.Transaction(func(tx *gorm.DB) error {
			_, err := applyLine(tx, link, &v1.ID, []ServerVersion{row})
			return err
		})
		mustErr(t, err, ErrVersionRejected)
		if after := h.snapshot(link.ID); after != before {
			t.Fatalf("the copy changed:\n%s\nwas\n%s", after, before)
		}
	})
}

// TestRefreshRefusesAContentHashThatIsNoHash: a server version whose
// content hash is not one, such as one with an escape sequence, is
// refused when the line is read, with the hash quoted, so it reaches no
// message raw.
func TestRefreshRefusesAContentHashThatIsNoHash(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _, serverID := h.linkedProject("demo")
	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	h.tamperList(func(v *apigen.Version) {
		if v.ID == v2.ID {
			v.ContentHash = "sha-\x1b]0;pwned\x07"
		}
	})
	_, err := h.svc.Refresh(ctxT(t), p.ID)
	mustErr(t, err, ErrUnsupportedServer)
	if strings.ContainsAny(err.Error(), "\x1b\x07") || !strings.Contains(err.Error(), `"sha-\x1b]0;pwned\a"`) {
		t.Fatalf("message %q", err)
	}
}

// A line the server lists that is not one chain, a version after the
// first not based on the one before it, is refused with
// ErrUnsupportedServer by every operation that reads it, never taken for
// a version recorded here (local.ErrBaseNotLatest), and the copy does not
// change.
func TestLineThatIsNotOneChain(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"refresh", "pull", "push", "rebase"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, _, serverID := h.linkedProject("demo")
			link := h.sync(p.ID).Link
			before := h.snapshot(link.ID)
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			s3 := h.fake.commit(serverID, testManifest("demo", "pandas >=2"), "")
			other := strings.Repeat("ab", 32)
			h.tamperList(func(v *apigen.Version) {
				if v.ID == s3.ID {
					v.BaseVersionID = &other
				}
			})
			if op == "push" || op == "rebase" {
				h.createVersion(p, "scipy >=1")
			}
			var err error
			switch op {
			case "refresh":
				_, err = h.svc.Refresh(ctxT(t), p.ID)
			case "pull":
				err = h.pullNow(PullRequest{ProjectID: p.ID}, nil)
			case "push":
				err = h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			case "rebase":
				err = h.rebaseNow(p.ID, nil)
			}
			mustErr(t, err, ErrUnsupportedServer)
			if errors.Is(err, local.ErrBaseNotLatest) {
				t.Fatalf("%s = %v, taken for a version recorded here", op, err)
			}
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the copy changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}
