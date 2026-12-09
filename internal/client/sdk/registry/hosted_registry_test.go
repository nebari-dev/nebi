package registry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The environment of TestHostedRegistry. It is not set in CI: the test
// writes to an account on a hosted registry.
const (
	// hostedRegistryEnv is the host and namespace to test in, such as
	// ghcr.io/some-user. The registry is reached over HTTPS.
	hostedRegistryEnv = "NEBI_TEST_HOSTED_REGISTRY"
	hostedUsernameEnv = "NEBI_TEST_HOSTED_USERNAME"
	hostedSecretEnv   = "NEBI_TEST_HOSTED_SECRET"
	// hostedRepository is the repository the test writes to, in the
	// namespace. It is not removed: the registry API has no request that
	// removes a repository.
	hostedRepository = "nebi-registry-probe"
)

// statusRecorder records the method, path and status of every request, and
// nothing that could hold a credential.
type statusRecorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	seen []string
}

func (r *statusRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	line := req.Method + " " + req.URL.Host + req.URL.Path
	if err != nil {
		line += " -> " + err.Error()
	} else {
		line += fmt.Sprintf(" -> %d", resp.StatusCode)
	}
	r.mu.Lock()
	r.seen = append(r.seen, line)
	r.mu.Unlock()
	return resp, err
}

// take returns the requests recorded since the last call.
func (r *statusRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.seen
	r.seen = nil
	return out
}

// errorClass names the Registry error err is, as the SDK's callers see it.
func errorClass(err error) string {
	if err == nil {
		return "ok"
	}
	for _, c := range []struct {
		err  error
		name string
	}{
		{ErrReferenceNotFound, "ErrReferenceNotFound"},
		{ErrDeleteUnsupported, "ErrDeleteUnsupported"},
		{ErrBrowseUnsupported, "ErrBrowseUnsupported"},
		{ErrAuthFailed, "ErrAuthFailed"},
		{ErrDenied, "ErrDenied"},
		{ErrUnreachable, "ErrUnreachable"},
		{ErrNotNebiBundle, "ErrNotNebiBundle"},
		{ErrBundleCorrupt, "ErrBundleCorrupt"},
	} {
		if errors.Is(err, c.err) {
			return c.name
		}
	}
	return "other"
}

// TestHostedRegistry records how a hosted registry answers what publish,
// import, browse and unpublish ask of it. It is how a host gets into
// deleteSupport: run it with -v against an account on the host and read
// the "delete by digest" line. It publishes one small bundle per run to
// the repository nebi-registry-probe in the namespace and deletes it
// again where the registry lets it.
//
// It fails only when the registry cannot be used at all (the bundle cannot
// be stored or read back); every other answer is logged, with the status
// of each request.
func TestHostedRegistry(t *testing.T) {
	target := os.Getenv(hostedRegistryEnv)
	if target == "" {
		t.Skipf("%s is not set", hostedRegistryEnv)
	}
	host, namespace, ok := strings.Cut(target, "/")
	if !ok || namespace == "" {
		t.Fatalf("%s must be host/namespace", hostedRegistryEnv)
	}
	username, secret := os.Getenv(hostedUsernameEnv), os.Getenv(hostedSecretEnv)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var id [4]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	run := hex.EncodeToString(id[:])
	repository := namespace + "/" + hostedRepository

	rec := &statusRecorder{base: http.DefaultTransport}
	reg, err := newOCIRegistry(RegistryConfig{Kind: KindOCI, Host: host, Username: username, Secret: secret}, &http.Client{Transport: rec})
	if err != nil {
		t.Fatal(err)
	}
	// step logs how one call ended and the requests it made.
	step := func(what string, err error) string {
		t.Helper()
		class := errorClass(err)
		t.Logf("%s: %s", what, class)
		if err != nil {
			t.Logf("    error: %v", err)
		}
		for _, line := range rec.take() {
			t.Logf("    %s", line)
		}
		return class
	}

	step("check", reg.Check(ctx))
	_, err = reg.Stat(ctx, Ref{Repository: repository + "-missing-" + run, Tag: "v1"})
	step("stat in a repository that does not exist", err)
	_, err = reg.Stat(ctx, Ref{Repository: repository, Tag: "missing-" + run})
	step("stat of a tag that does not exist (the repository may not exist yet either)", err)

	b := importBundle("probe-" + run)
	tag := "probe-" + run
	obj, err := reg.Put(ctx, repository, tag, b, nil)
	if step("put", err) != "ok" {
		t.Fatalf("the bundle could not be stored: %v", err)
	}
	t.Logf("    stored as %s", obj.ID)

	got, err := reg.Stat(ctx, Ref{Repository: repository, Tag: tag})
	if step("stat by tag", err) != "ok" || got.ID != obj.ID {
		t.Fatalf("Stat = %+v, %v; want %s", got, err, obj.ID)
	}
	read, _, err := reg.Get(ctx, Ref{Repository: repository, ID: obj.ID})
	if step("get by digest", err) != "ok" || !bytes.Equal(read.Manifest, b.Manifest) || !bytes.Equal(read.Lock, b.Lock) {
		t.Fatalf("the bundle read back differs: %v", err)
	}

	tags, _, err := reg.ListTags(ctx, repository, Page{Limit: 5})
	step(fmt.Sprintf("list tags (%d returned)", len(tags)), err)
	repos, _, err := reg.ListRepositories(ctx, namespace, Page{Limit: 5})
	step(fmt.Sprintf("list repositories (%d returned)", len(repos)), err)

	deleted := step("delete by digest", reg.Delete(ctx, repository, obj.ID))
	_, err = reg.Stat(ctx, Ref{Repository: repository, Tag: tag})
	step("stat by tag after the delete", err)
	_, err = reg.Stat(ctx, Ref{Repository: repository, ID: obj.ID})
	if step("stat by digest after the delete", err) == "ok" && deleted == "ok" {
		t.Errorf("the delete succeeded and the manifest is still there")
	}
	step("delete by digest again", reg.Delete(ctx, repository, obj.ID))

	// The same through the Service, as nebi publish and nebi unpublish.
	e := newTestEnv(t, realRegistries)
	saved := e.addRegistry(AddRegistryRequest{Name: "hosted", URL: "https://" + target, Username: username, Secret: secret})
	t.Logf("a registry added for %s starts with unpublish %s", host, saved.Unpublish)
	// A host the table lists as unsupported is not asked; reset the value
	// so the unpublish below asks the registry whatever the table says.
	if _, err := e.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: saved.ID, ResetUnpublish: true}); err != nil {
		t.Fatal(err)
	}
	p, v := e.createProject("probe-" + run)
	publish := PublishTarget{RegistryID: saved.ID, Repository: repository, Tag: "sdk-" + run}
	done := e.publish(p.ID, v.ID, publish)
	t.Logf("publish job: %s %s\n%s", done.Status, done.Error, e.logs(done.ID))
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("publish ended %s", done.Status)
	}
	done = e.publish(p.ID, v.ID, publish)
	t.Logf("publish again job: %s %s\n%s", done.Status, done.Error, e.logs(done.ID))
	pub := e.row(p.ID, v.ID, saved.ID)
	done = e.unpublish(pub.ID)
	t.Logf("unpublish job: %s %s\n%s", done.Status, done.Error, e.logs(done.ID))
	t.Logf("after the unpublish the registry's unpublish value is %s", e.record(saved.ID).Unpublish)
	if done.Status == jobs.StatusCompleted {
		if _, err := reg.Stat(ctx, Ref{Repository: repository, ID: pub.Digest}); !errors.Is(err, ErrReferenceNotFound) {
			t.Errorf("the unpublish completed and the manifest is still there: %v", err)
		}
	}

	t.Logf("RESULT %s: delete by digest: %s", host, deleted)
}
