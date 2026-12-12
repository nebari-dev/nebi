package server

import (
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// rejection is a refusal of a pushed version by the server, and the error
// a push maps it to, with its whole message for the version short and the
// server host.
type rejection struct {
	code    apigen.ErrorCode
	details map[string]any
	want    error
	message func(host, short string) string
}

func versionRejections() []rejection {
	return []rejection{
		{apigen.ErrorCodeVersionIDMismatch, nil, ErrVersionRejected, func(host, short string) string {
			return "a version was rejected: " + host + " refused version " + short + ": its ID or content hash does not match its files"
		}},
		{apigen.ErrorCodeInvalidVersion, nil, ErrVersionRejected, func(host, short string) string {
			return "a version was rejected: " + host + " refused version " + short + ": its pixi.toml does not parse or its pixi.lock is empty"
		}},
		{apigen.ErrorCodeInvalidCreationTime, map[string]any{"server_time": "2026-12-11T09:00:00Z"}, ErrVersionRejected, func(host, short string) string {
			return "a version was rejected: " + host + " refused version " + short +
				": it is dated more than five minutes after the server's clock (2026-12-11T09:00:00Z); correct this machine's clock and rebase"
		}},
	}
}

// refuseOp makes the fake server refuse every call of op with the
// rejection, until it is cleared.
func (h *linkHarness) refuseOp(op string, r rejection) {
	h.fake.setRefuse(func(got, _ string, _ *string) *refusal {
		if got == op {
			return &refusal{status: http.StatusUnprocessableEntity, code: r.code, details: r.details}
		}
		return nil
	})
}

// The server's refusal of a version on a push of a linked project is
// ErrVersionRejected with what was wrong. The link stays as it was (not
// gone, not denied), the copy and the versions here do not change, the
// version stays ready to push, and the next push the server accepts sends
// it.
func TestPushVersionRejected(t *testing.T) {
	t.Parallel()
	for _, r := range versionRejections() {
		t.Run(string(r.code), func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1, serverID := h.linkedProject("demo", "python >=3.12")
			a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
			link := h.linkOf(p.ID)
			h.refresh(p.ID)
			before, here := h.snapshot(link.ID), h.localState(p.ID)

			h.refuseOp("pushVersion", r)
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			if !errors.Is(err, r.want) {
				t.Fatalf("push = %v, want %v", err, r.want)
			}
			if want := r.message(h.row().URL[len("http://"):], local.ShortID(a2.ID)); err.Error() != want {
				t.Fatalf("message\n%q\nwant\n%q", err.Error(), want)
			}
			if l := h.linkOf(p.ID); l.Status != linkOK {
				t.Fatalf("the refusal marked the link %s", l.Status)
			}
			if h.snapshot(link.ID) != before || h.localState(p.ID) != here {
				t.Fatal("the refusal changed the copy or the versions here")
			}
			if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID}) {
				t.Fatalf("server line %v", got)
			}
			if got := states(h.rows(p.ID)); !equal(got, want(a2.ID, SyncReadyToPush, v1.ID, SyncOnServer)) {
				t.Fatalf("rows %v", got)
			}

			h.fake.setRefuse(nil)
			h.mustPush(PushRequest{ProjectID: p.ID})
			if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID}) {
				t.Fatalf("server line after the next push %v", got)
			}
		})
	}
}

// The server's refusal of the first version, or of the name, on a first
// push: ErrVersionRejected with what was wrong, or local.ErrInvalidName.
// No link is made and no server project exists, the versions here do not
// change, and the next push the server accepts creates the project.
func TestFirstPushVersionRejected(t *testing.T) {
	t.Parallel()
	cases := versionRejections()
	cases = append(cases, rejection{apigen.ErrorCodeInvalidName, nil, local.ErrInvalidName, func(host, _ string) string {
		return local.ErrInvalidName.Error() + ": " + host + " refused the name demo"
	}})
	for _, r := range cases {
		t.Run(string(r.code), func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1 := h.createProject("demo", "python >=3.12")
			here := h.localState(p.ID)

			h.refuseOp("createProject", r)
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			if !errors.Is(err, r.want) {
				t.Fatalf("push = %v, want %v", err, r.want)
			}
			want := r.message(h.row().URL[len("http://"):], local.ShortID(v1.ID))
			if r.code == apigen.ErrorCodeInvalidCreationTime {
				want = "a version was rejected: " + h.row().URL[len("http://"):] + " refused version " + local.ShortID(v1.ID) +
					", the project's first: it is dated more than five minutes after the server's clock (2026-12-11T09:00:00Z); push again once the server's clock is within five minutes of it, and correct this machine's clock for the versions to come"
			}
			if err.Error() != want {
				t.Fatalf("message\n%q\nwant\n%q", err.Error(), want)
			}
			if n := h.linkCount(p.ID); n != 0 {
				t.Fatalf("%d links after a refused first push", n)
			}
			if ids := h.fakeProjectsNamed("demo"); len(ids) != 0 {
				t.Fatalf("the server has projects %v", ids)
			}
			if h.localState(p.ID) != here {
				t.Fatal("the refusal changed the versions here")
			}
			if ps := h.sync(p.ID); ps.State != StateNotLinked {
				t.Fatalf("after the refusal: %+v", ps)
			}

			h.fake.setRefuse(nil)
			h.mustPush(PushRequest{ProjectID: p.ID})
			ids := h.fakeProjectsNamed("demo")
			if len(ids) != 1 || !reflect.DeepEqual(h.fake.line(ids[0]), []string{v1.ID}) || h.linkOf(p.ID).ServerProjectID != ids[0] {
				t.Fatalf("after the next push: projects %v", ids)
			}
		})
	}
}

// A first push whose first version the server refuses for its creation
// time makes no link, so a rebase cannot date the version again, and a
// version recorded after it is based on it and refused with it: the push
// is taken once the server's clock is within five minutes of it. When a
// later version is the one refused, the first version made the link, and
// a rebase dates the refused one again.
func TestFirstPushCreationTime(t *testing.T) {
	t.Parallel()
	t.Run("the first version", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		h.fake.mu.Lock()
		h.fake.now = func() time.Time { return time.Now().Add(-time.Hour) }
		h.fake.mu.Unlock()
		p, v1 := h.createProject("demo", "python >=3.12")
		var vr *VersionRejectedError
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.As(err, &vr) || vr.VersionID != v1.ID || vr.Reason != RejectedCreationTime ||
			strings.Contains(err.Error(), "rebase") || !strings.Contains(err.Error(), "push again once the server's clock") {
			t.Fatalf("first push = %v", err)
		}
		if _, err := h.svc.Rebase(ctxT(t), p.ID); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("rebase = %v, want ErrNotLinked", err)
		}
		h.createVersion(p, "python >=3.12", "pandas >=2")
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.As(err, &vr) || vr.VersionID != v1.ID {
			t.Fatalf("push after a new version = %v, want the first version refused", err)
		}
		h.fake.mu.Lock()
		h.fake.now = time.Now
		h.fake.mu.Unlock()
		h.mustPush(PushRequest{ProjectID: p.ID})
	})
	t.Run("a later version", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _ := h.createProject("demo", "python >=3.12")
		v2 := h.recordAt(p, testManifest("demo", "python >=3.12", "numpy >=2"), time.Now().Add(time.Hour))
		var vr *VersionRejectedError
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.As(err, &vr) || vr.VersionID != v2.ID || !strings.HasSuffix(err.Error(), "correct this machine's clock and rebase") {
			t.Fatalf("first push = %v", err)
		}
		if n := h.linkCount(p.ID); n != 1 {
			t.Fatalf("%d links", n)
		}
		h.mustRebase(p.ID)
		h.mustPush(PushRequest{ProjectID: p.ID})
	})
}
