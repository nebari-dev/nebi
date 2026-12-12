package server

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// A version with the same files as one on the server is still pushed, and
// the push's log says which version has them (the content hash is used for
// nothing else): a version already in the line, or one this push sent
// before it.
func TestPushSaysWhenFilesAreOnTheServer(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	a3 := h.createVersion(p, "python >=3.12")
	a4 := h.createVersion(p, "python >=3.12", "numpy >=2")
	if a3.ContentHash != v1.ContentHash || a4.ContentHash != a2.ContentHash {
		t.Fatal("the versions do not have the same files")
	}

	var log bytes.Buffer
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, &log); err != nil {
		t.Fatal(err)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID, a3.ID, a4.ID}) {
		t.Fatalf("server line %v", got)
	}
	var pushed []string
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.HasPrefix(line, "pushed version") {
			pushed = append(pushed, line)
		}
	}
	short := local.ShortID
	want := []string{
		"pushed version " + short(a2.ID) + " (1 of 3)",
		"pushed version " + short(a3.ID) + " (2 of 3); it has the same files as version " + short(v1.ID) + " on the server",
		"pushed version " + short(a4.ID) + " (3 of 3); it has the same files as version " + short(a2.ID) + " on the server",
	}
	if !reflect.DeepEqual(pushed, want) {
		t.Fatalf("log lines\n%s\nwant\n%s", strings.Join(pushed, "\n"), strings.Join(want, "\n"))
	}
}
