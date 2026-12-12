package server

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// pushResult pushes through Push and its job and returns the job's
// result, failing the test unless the job completed.
func (h *linkHarness) pushResult(req PushRequest) PushResult {
	h.t.Helper()
	done := h.pushJob(req)
	if done.Status != jobs.StatusCompleted {
		h.t.Fatalf("push job ended %s: %s", done.Status, done.Error)
	}
	var res PushResult
	if err := json.Unmarshal(done.Result, &res); err != nil {
		h.t.Fatalf("push result %q: %v", done.Result, err)
	}
	return res
}

// A push's result says what the server took, not what the check before
// it expected: a first push that finds the server project, with every
// version, tag and record, links to it and changes nothing, sending no
// tag or record.
func TestPushReportsWhatItDid(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setTag(p, "stable", v2.ID)
	h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))

	res := h.pushResult(PushRequest{ProjectID: p.ID})
	want := PushResult{CreatedProject: true, Pushed: []string{v1.ID, v2.ID}, Tags: []PushedTag{{Name: "stable", VersionID: v2.ID}}, PublicationsSet: 1}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("first push\n%+v\nwant\n%+v", res, want)
	}

	// Another version, a tag moved and removed, a record removed.
	v3 := h.createVersion(p, "python >=3.12", "pandas >=2")
	h.setTag(p, "v3", v3.ID)
	h.deleteTag(p, "stable")
	h.setRefs(p.ID)
	res = h.pushResult(PushRequest{ProjectID: p.ID})
	want = PushResult{Pushed: []string{v3.ID}, Tags: []PushedTag{{Name: "stable"}, {Name: "v3", VersionID: v3.ID}}, PublicationsRemoved: 1}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("second push\n%+v\nwant\n%+v", res, want)
	}

	// The link is removed and the project pushed again.
	if err := h.svc.Unlink(ctxT(t), h.linkOf(p.ID).ID); err != nil {
		t.Fatal(err)
	}
	tags, pubs := h.fake.count("setTag")+h.fake.count("deleteTag"), h.fake.count("setPublication")+h.fake.count("deletePublication")
	res = h.pushResult(PushRequest{ProjectID: p.ID})
	want = PushResult{LinkedProject: true, Pushed: []string{}, Tags: []PushedTag{}}
	if !reflect.DeepEqual(res, want) {
		t.Fatalf("push after the link was removed\n%+v\nwant\n%+v", res, want)
	}
	if h.fake.count("setTag")+h.fake.count("deleteTag") != tags || h.fake.count("setPublication")+h.fake.count("deletePublication") != pubs {
		t.Fatal("the push sent a tag or a record the server had")
	}
}
