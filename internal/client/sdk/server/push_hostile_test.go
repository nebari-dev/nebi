package server

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// tamperCreate makes the fake server's answers to a first push, 200 or
// 201, changed by f.
func (h *linkHarness) tamperCreate(f func(p *apigen.Project)) {
	h.ts.stub.CreateProjectFunc = func(ctx context.Context, req apigen.CreateProjectRequestObject) (apigen.CreateProjectResponseObject, error) {
		out, err := h.fake.createProject(ctx, req)
		switch got := out.(type) {
		case apigen.CreateProject201JSONResponse:
			p := apigen.Project(got)
			f(&p)
			return apigen.CreateProject201JSONResponse(p), err
		case apigen.CreateProject200JSONResponse:
			p := apigen.Project(got)
			f(&p)
			return apigen.CreateProject200JSONResponse(p), err
		}
		return out, err
	}
}

// sendFirstPush sends the first push of the project's version id under
// name, as a push does, and ignores the answer: a first push whose answer
// was lost.
func (h *linkHarness) sendFirstPush(name string, c *apiClient, body *serverapi.PushVersionRequest) {
	h.t.Helper()
	resp, err := c.api.CreateProjectWithResponse(ctxT(h.t), serverapi.CreateProjectRequest{Name: name, Version: *body})
	if err := c.check(resp, err); err != nil {
		h.t.Fatal(err)
	}
}

// A first push answered with a project the spec rules out (another name,
// an ID that is not a UUID, a 201 whose version is not the one sent, a 200
// whose line does not start with it) fails with ErrUnsupportedServer, and
// no link is made.
func TestFirstPushRefusesWhatTheSpecRulesOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// again sends the first push before the push, so the push is
		// answered 200.
		again  bool
		tamper func(h *linkHarness) func(p *apigen.Project)
	}{
		{"a 201 with another name", false, func(*linkHarness) func(p *apigen.Project) {
			return func(p *apigen.Project) { p.Name = "other" }
		}},
		{"a 201 with an ID that is not a UUID", false, func(*linkHarness) func(p *apigen.Project) {
			return func(p *apigen.Project) { p.ID = "demo" }
		}},
		{"a 201 with another version", false, func(*linkHarness) func(p *apigen.Project) {
			return func(p *apigen.Project) { p.LatestVersion.ID = strings.Repeat("0", 64) }
		}},
		{"a 200 with another name", true, func(*linkHarness) func(p *apigen.Project) {
			return func(p *apigen.Project) { p.Name = "other" }
		}},
		{"a 200 with an ID that is not a UUID", true, func(*linkHarness) func(p *apigen.Project) {
			return func(p *apigen.Project) { p.ID = "demo" }
		}},
		{"a 200 naming a project whose line starts with another version", true, func(h *linkHarness) func(p *apigen.Project) {
			other := h.fake.addProject("elsewhere")
			first := h.fake.commit(other, testManifest("elsewhere", "numpy >=2"), "")
			h.fake.commit(other, testManifest("elsewhere", "numpy >=2", "scipy >=1"), "")
			return func(p *apigen.Project) {
				p.ID, p.VersionCount, p.LatestVersion.ID = other, 2, first.ID
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1 := h.createProject("demo", "python >=3.12")
			if tc.again {
				c, body := h.sentBody(p.ID, v1.ID, ref(v1.ID, "acme/demo", "one"))
				body.Publications = nil
				h.sendFirstPush("demo", c, body)
			}
			h.tamperCreate(tc.tamper(h))
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			mustErr(t, err, ErrUnsupportedServer)
			if n := h.linkCount(p.ID); n != 0 {
				t.Fatalf("%d links after the answer %q", n, tc.name)
			}
		})
	}
}

// A first push sent again is answered 200 with the project as it is now. A
// project that has more versions since is linked once its line is read to
// start with the version sent.
func TestFirstPushSentAgainAfterTeammatesPush(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	c, body := h.sentBody(p.ID, v1.ID, ref(v1.ID, "acme/demo", "one"))
	body.Publications = nil
	h.sendFirstPush("demo", c, body)
	serverID := h.fakeProjectsNamed("demo")[0]
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")

	lists := h.fake.count("listVersions")
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
		t.Fatalf("push: %v", err)
	}
	if h.fake.count("listVersions") == lists {
		t.Fatal("the first version of the line was not read")
	}
	link := h.linkOf(p.ID)
	if link.ServerProjectID != serverID {
		t.Fatalf("link to %s, want %s", link.ServerProjectID, serverID)
	}
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, s2.ID}) {
		t.Fatalf("copy %v", got)
	}
}

// A push answered with another version than the one sent, a tag write
// answered with the tag on another version, and a publication record write
// answered with another record fail with ErrUnsupportedServer, and the
// copy does not record the answer.
func TestPushRefusesAnswersThatDoNotMatch(t *testing.T) {
	t.Parallel()

	t.Run("a version", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, v1, _ := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		h.ts.stub.PushVersionFunc = func(ctx context.Context, req apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error) {
			out, err := h.fake.pushVersion(ctx, req)
			if got, ok := out.(apigen.PushVersion201JSONResponse); ok {
				got.ID = strings.Repeat("a", 64)
				return got, err
			}
			return out, err
		}
		err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
		mustErr(t, err, ErrUnsupportedServer)
		if got := h.copyIDs(h.linkOf(p.ID).ID); !reflect.DeepEqual(got, []string{v1.ID}) {
			t.Fatalf("copy %v, want only v1: the answer was recorded", got)
		}
	})

	t.Run("a tag", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, v1, _ := h.linkedProject("demo", "python >=3.12")
		a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
		h.mustPush(PushRequest{ProjectID: p.ID})
		h.setTag(p, "stable", a2.ID)
		link := h.linkOf(p.ID)
		h.ts.stub.SetTagFunc = func(ctx context.Context, req apigen.SetTagRequestObject) (apigen.SetTagResponseObject, error) {
			out, err := h.fake.setTagOp(ctx, req)
			if got, ok := out.(apigen.SetTag200JSONResponse); ok {
				got.VersionID = v1.ID
				return got, err
			}
			return out, err
		}
		err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
		mustErr(t, err, ErrUnsupportedServer)
		if got := h.copyTags(link.ID); len(got) != 0 {
			t.Fatalf("copy tags %v: the answer was recorded", got)
		}
	})

	for _, tc := range []struct {
		field  string
		tamper func(p *apigen.Publication, teammate apigen.Publication, v1 string)
	}{
		{"another host", func(p *apigen.Publication, _ apigen.Publication, _ string) { p.Host = "quay.io" }},
		{"another repository", func(p *apigen.Publication, _ apigen.Publication, _ string) { p.Repository = "acme/other" }},
		{"another tag", func(p *apigen.Publication, _ apigen.Publication, _ string) { p.Tag = "two" }},
		{"another version", func(p *apigen.Publication, _ apigen.Publication, v1 string) { p.VersionID = v1 }},
		{"another digest", func(p *apigen.Publication, _ apigen.Publication, _ string) { p.Digest = "sha256:other" }},
		{"a teammate's record", func(p *apigen.Publication, teammate apigen.Publication, _ string) { *p = teammate }},
	} {
		t.Run("a publication record answered with "+tc.field, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1, serverID := h.linkedProject("demo", "python >=3.12")
			a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
			h.mustPush(PushRequest{ProjectID: p.ID})
			teammate := apigen.PublicationReference{Host: "quay.io", Repository: "team/demo", Tag: "x", Digest: "sha256:xx"}
			h.fake.setPublication(serverID, teammate, v1.ID)
			link := h.linkOf(p.ID)
			h.refresh(p.ID)
			before := h.copyPubs(link.ID)
			h.fake.mu.Lock()
			theirs := h.fake.projects[serverID].pubs[publicationKey{teammate.Host, teammate.Repository, teammate.Tag}]
			h.fake.mu.Unlock()

			h.setRefs(p.ID, ref(a2.ID, "acme/demo", "one"))
			h.ts.stub.SetPublicationFunc = func(ctx context.Context, req apigen.SetPublicationRequestObject) (apigen.SetPublicationResponseObject, error) {
				out, err := h.fake.setPublicationOp(ctx, req)
				if got, ok := out.(apigen.SetPublication200JSONResponse); ok {
					pub := apigen.Publication(got)
					tc.tamper(&pub, theirs, v1.ID)
					return apigen.SetPublication200JSONResponse(pub), err
				}
				return out, err
			}
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			mustErr(t, err, ErrUnsupportedServer)
			if got := h.copyPubs(link.ID); !reflect.DeepEqual(got, before) {
				t.Fatalf("copy records %v, want %v: the answer was recorded", got, before)
			}
		})
	}
}
