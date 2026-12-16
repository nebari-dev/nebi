package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// The tests in this file run the access calls against the test server of
// apitest, to answer what the real server never does. The real server's
// answers are in access_realserver_test.go.

// accessFake answers the access operations with a list that tests change,
// and counts the requests.
type accessFake struct {
	list     atomic.Pointer[apigen.AccessList]
	write    atomic.Pointer[apigen.AccessWriteResult]
	users    atomic.Pointer[apigen.UserList]
	requests atomic.Int64
}

func validShare(kind apigen.SubjectKind, name string, role apigen.Role) apigen.Share {
	return apigen.Share{
		Subject: apigen.Subject{Kind: kind, ID: uuid.NewString(), Name: name},
		Role:    role,
		GivenBy: apigen.UserRef{ID: uuid.NewString(), Username: "alice"},
		GivenAt: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
	}
}

func newAccessFake(stub *apitest.Stub) *accessFake {
	f := &accessFake{}
	f.list.Store(&apigen.AccessList{Role: apigen.RoleOwner, Shares: []apigen.Share{validShare(apigen.SubjectKindUser, "alice", apigen.RoleOwner)}})
	f.users.Store(&apigen.UserList{Users: []apigen.UserRef{{ID: uuid.NewString(), Username: "bob"}}})
	stub.ListAccessFunc = func(context.Context, apigen.ListAccessRequestObject) (apigen.ListAccessResponseObject, error) {
		f.requests.Add(1)
		return apigen.ListAccess200JSONResponse(*f.list.Load()), nil
	}
	stub.SetAccessFunc = func(_ context.Context, req apigen.SetAccessRequestObject) (apigen.SetAccessResponseObject, error) {
		f.requests.Add(1)
		if w := f.write.Load(); w != nil {
			return apigen.SetAccess200JSONResponse(*w), nil
		}
		sh := validShare(apigen.SubjectKind(req.Kind), "bob", req.Body.Role)
		sh.Subject.ID = req.SubjectID
		return apigen.SetAccess200JSONResponse{Share: &sh, Changed: true, Access: f.list.Load()}, nil
	}
	stub.RemoveAccessFunc = func(context.Context, apigen.RemoveAccessRequestObject) (apigen.RemoveAccessResponseObject, error) {
		f.requests.Add(1)
		return apigen.RemoveAccess200JSONResponse{Access: f.list.Load()}, nil
	}
	stub.SearchUsersFunc = func(context.Context, apigen.SearchUsersRequestObject) (apigen.SearchUsersResponseObject, error) {
		f.requests.Add(1)
		return apigen.SearchUsers200JSONResponse(*f.users.Load()), nil
	}
	return f
}

// tableRows is how many rows each table of this machine's database holds.
func tableRows(t *testing.T, h *harness) string {
	t.Helper()
	var tables []string
	if err := h.db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").Scan(&tables).Error; err != nil {
		t.Fatal(err)
	}
	out := ""
	for _, name := range tables {
		var n int64
		if err := h.db.Table(name).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%s %d\n", name, n)
	}
	return out
}

// Each call asks the server: two lists are two requests, and a change on
// the server shows at the next one. Nothing is written to this machine's
// database.
func TestAccessAsksTheServerEachTime(t *testing.T) {
	h := newLinkHarness(t)
	f := newAccessFake(h.ts.stub)
	p, _ := h.createProject("demo", "python >=3.12")
	serverID := uuid.NewString()
	h.linkOnly(p, serverID)
	before := tableRows(t, h.harness)

	for i := range 2 {
		a, err := h.svc.ListAccess(ctxT(t), AccessTarget{ProjectID: p.ID})
		if err != nil || len(a.Shares) != 1+i || a.ServerProjectID != serverID {
			t.Fatalf("list %d: %+v, %v", i, a, err)
		}
		next := *f.list.Load()
		next.Shares = append(next.Shares, validShare(apigen.SubjectKindGroup, "team", apigen.RoleView))
		f.list.Store(&next)
	}
	for range 2 {
		if _, err := h.svc.SearchUsers(ctxT(t), SearchRequest{Search: "b"}); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.requests.Load(); n != 4 {
		t.Fatalf("%d requests, want 4", n)
	}
	if after := tableRows(t, h.harness); after != before {
		t.Fatalf("the calls changed this machine's database: %v, then %v", before, after)
	}
}

// A share, an owner or a giver the server no longer has comes with its ID
// and no name, and is kept.
func TestAccessKeepsSubjectsWithNoName(t *testing.T) {
	h := newLinkHarness(t)
	f := newAccessFake(h.ts.stub)
	gone := validShare(apigen.SubjectKindGroup, "", apigen.RoleEdit)
	gone.GivenBy.Username = ""
	f.list.Store(&apigen.AccessList{Role: apigen.RoleView, Shares: []apigen.Share{validShare(apigen.SubjectKindUser, "alice", apigen.RoleOwner), gone}})

	a, err := h.svc.ListAccess(ctxT(t), AccessTarget{ServerProjectID: uuid.NewString()})
	if err != nil {
		t.Fatal(err)
	}
	if a.CanManage() || a.Role != RoleView || a.Shares[1].Subject.Name != "" || a.Shares[1].Subject.ID != gone.Subject.ID {
		t.Fatalf("access %+v", a)
	}
}

// An answer that is not the spec's is a server this client cannot use.
func TestAccessRefusesBadAnswers(t *testing.T) {
	h := newLinkHarness(t)
	f := newAccessFake(h.ts.stub)
	target := AccessTarget{ServerProjectID: uuid.NewString()}

	lists := map[string]func(l *apigen.AccessList){
		"unknown role":     func(l *apigen.AccessList) { l.Role = "admin" },
		"shares null":      func(l *apigen.AccessList) { l.Shares = nil },
		"share of no kind": func(l *apigen.AccessList) { l.Shares[0].Subject.Kind = "team" },
		"subject ID":       func(l *apigen.AccessList) { l.Shares[0].Subject.ID = "1" },
		"NUL in a name":    func(l *apigen.AccessList) { l.Shares[0].Subject.Name = "a\x00" },
		"long name":        func(l *apigen.AccessList) { l.Shares[0].Subject.Name = strings.Repeat("a", maxUsernameBytes+1) },
		"share role":       func(l *apigen.AccessList) { l.Shares[0].Role = "editor" },
		"giver ID":         func(l *apigen.AccessList) { l.Shares[0].GivenBy.ID = "" },
		"no time":          func(l *apigen.AccessList) { l.Shares[0].GivenAt = time.Time{} },
		"long group name": func(l *apigen.AccessList) {
			l.Shares[0].Subject = apigen.Subject{Kind: apigen.SubjectKindGroup, ID: uuid.NewString(), Name: strings.Repeat("g", maxGroupNameBytes+1)}
		},
		"NUL in the giver": func(l *apigen.AccessList) { l.Shares[0].GivenBy.Username = "\x00" },
	}
	for name, edit := range lists {
		l := apigen.AccessList{Role: apigen.RoleOwner, Shares: []apigen.Share{validShare(apigen.SubjectKindUser, "alice", apigen.RoleOwner)}}
		edit(&l)
		f.list.Store(&l)
		if _, err := h.svc.ListAccess(ctxT(t), target); !errors.Is(err, ErrUnsupportedServer) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A write that answers another share, no share, a previous role that
	// is not one, a bad access list, or none after a give.
	bob := uuid.NewString()
	good := &apigen.AccessList{Role: apigen.RoleOwner, Shares: []apigen.Share{validShare(apigen.SubjectKindUser, "alice", apigen.RoleOwner)}}
	other := validShare(apigen.SubjectKindUser, "carol", apigen.RoleEdit)
	same := validShare(apigen.SubjectKindUser, "bob", apigen.RoleEdit)
	same.Subject.ID = bob
	for name, w := range map[string]apigen.AccessWriteResult{
		"another share":         {Share: &other, Changed: true, Access: good},
		"no share":              {Changed: true, Access: good},
		"previous role":         {Share: &same, PreviousRole: new(apigen.Role("admin")), Access: good},
		"a bad access list":     {Share: &same, Changed: true, Access: &apigen.AccessList{Role: "admin", Shares: good.Shares}},
		"no access after a PUT": {Share: &same, Changed: true},
	} {
		f.write.Store(&w)
		if _, err := h.svc.SetAccess(ctxT(t), target, SubjectUser, bob, RoleEdit); !errors.Is(err, ErrUnsupportedServer) {
			t.Errorf("%s: %v", name, err)
		}
	}

	users := map[string]apigen.UserList{
		"users null":  {},
		"no username": {Users: []apigen.UserRef{{ID: uuid.NewString()}}},
		"user ID":     {Users: []apigen.UserRef{{ID: "x", Username: "bob"}}},
	}
	for name, l := range users {
		f.users.Store(&l)
		if _, err := h.svc.SearchUsers(ctxT(t), SearchRequest{}); !errors.Is(err, ErrUnsupportedServer) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Only an answer in the server's error shape is one of the refusals: a
// 404 or a 403 from something in front of the server says nothing about
// the project, and is a *ServerError.
func TestAccessRefusalsNeedTheServersShape(t *testing.T) {
	h := newLinkHarness(t)
	target := AccessTarget{ServerProjectID: uuid.NewString()}
	subject := uuid.NewString()

	cases := []struct {
		name   string
		answer http.HandlerFunc
		want   error
	}{
		{"last owner", func(w http.ResponseWriter, _ *http.Request) {
			apitest.WriteError(w, http.StatusConflict, apigen.ErrorCodeLastOwner, "last owner", nil)
		}, ErrLastOwner},
		{"forbidden", func(w http.ResponseWriter, _ *http.Request) {
			apitest.WriteError(w, http.StatusForbidden, apigen.ErrorCodeForbidden, "no", nil)
		}, ErrAccessForbidden},
		{"subject not found", func(w http.ResponseWriter, _ *http.Request) {
			apitest.WriteError(w, http.StatusNotFound, apigen.ErrorCodeNotFound, "no", map[string]any{"subject_kind": "user", "subject_id": subject})
		}, ErrAccessNotFound},
		{"invalid parameter", func(w http.ResponseWriter, _ *http.Request) {
			apitest.WriteError(w, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, "no", map[string]any{"parameter": "subject_id"})
		}, ErrInvalidParameter},
	}
	for _, c := range cases {
		h.ts.answer(c.answer)
		_, err := h.svc.SetAccess(ctxT(t), target, SubjectUser, subject, RoleView)
		ae := accessErr(t, err, c.want)
		if ae.Host != h.ts.host() || ae.ServerProjectID != target.ServerProjectID {
			t.Errorf("%s: %+v", c.name, ae)
		}
		if c.want == ErrAccessNotFound && (ae.SubjectKind != SubjectUser || ae.SubjectID != subject) {
			t.Errorf("%s: %+v", c.name, ae)
		}
	}

	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusConflict} {
		h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("<html>proxy</html>"))
		})
		_, err := h.svc.ListAccess(ctxT(t), target)
		var se *ServerError
		if !errors.As(err, &se) || se.Status != status || errors.Is(err, ErrAccessNotFound) || errors.Is(err, ErrAccessForbidden) || errors.Is(err, ErrLastOwner) {
			t.Errorf("a %d not in the server's shape: %v", status, err)
		}
	}
	h.ts.answer(nil)
}
