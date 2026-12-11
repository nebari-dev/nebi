package artifact

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/contenthash"
)

var fullVersionID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestVersionIDChangesWithEveryInput(t *testing.T) {
	base := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	at := time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)
	in := func(base *string, manifest, lock, author string, at time.Time) VersionInputs {
		return VersionInputs{Base: base, Manifest: manifest, Lock: lock, Author: author, CreatedAt: at}
	}
	ref := VersionID(in(&base, "[workspace]\n", "version: 6\n", "alice", at))
	if !fullVersionID.MatchString(ref) {
		t.Fatalf("VersionID = %q, want 64 lowercase hex characters", ref)
	}
	if again := VersionID(in(&base, "[workspace]\n", "version: 6\n", "alice", at.In(time.FixedZone("x", 3600)))); again != ref {
		t.Fatal("the same instant in another time zone must give the same ID")
	}
	cases := map[string]string{
		"no base":       VersionID(in(nil, "[workspace]\n", "version: 6\n", "alice", at)),
		"other base":    VersionID(in(&other, "[workspace]\n", "version: 6\n", "alice", at)),
		"other toml":    VersionID(in(&base, "[workspace]\n# x\n", "version: 6\n", "alice", at)),
		"other lock":    VersionID(in(&base, "[workspace]\n", "version: 6\n# x\n", "alice", at)),
		"other author":  VersionID(in(&base, "[workspace]\n", "version: 6\n", "bob", at)),
		"other time":    VersionID(in(&base, "[workspace]\n", "version: 6\n", "alice", at.Add(time.Microsecond))),
		"shifted field": VersionID(in(&base, "[workspace]\nversion: 6\n", "", "alice", at)),
	}
	for name, id := range cases {
		if id == ref {
			t.Errorf("%s: want a different ID", name)
		}
	}
}

// TestVersionIDKnownValues pins the hash, so a version ID computed on one
// machine, by the client or by the server, is the same on every other.
// The values were computed by the hash before it moved here from
// internal/client/sdk/local, and checked against an independent
// implementation of the encoding.
func TestVersionIDKnownValues(t *testing.T) {
	base := "9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"
	in := VersionInputs{
		Base:      &base,
		Manifest:  "[workspace]\nname = \"demo\"\n",
		Lock:      "version: 6\n",
		Author:    "alice",
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.UTC),
	}
	if got, want := VersionID(in), "fd7c41132265ef9a762e67947aeea8800799ac87ee541f9ebdf8ad14065d569f"; got != want {
		t.Errorf("VersionID = %s, want %s", got, want)
	}
	in.Base = nil
	if got, want := VersionID(in), "d0e0f3c63e5cbae1476b8382e15f0faa9b1f575fead23f329b88db5df45e8d34"; got != want {
		t.Errorf("VersionID with no base = %s, want %s", got, want)
	}
	// The content hash of the same files, which a server checks next to
	// the version ID.
	if got, want := contenthash.Hash(in.Manifest, in.Lock), "sha-5869dbcbcc94"; got != want {
		t.Errorf("contenthash.Hash = %s, want %s", got, want)
	}
}
