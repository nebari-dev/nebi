package artifact

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
	"time"
)

func TestArchiveName(t *testing.T) {
	id := "3f9a2c1d4e5b6a7980f1e2d3c4b5a69788796a5b4c3d2e1f0a9b8c7d6e5f4a3b"
	for _, c := range []struct{ project, id, want string }{
		{"my-analysis", id, "my-analysis-3f9a2c1.zip"},
		{"a.b_c", id, "a.b_c-3f9a2c1.zip"},
		{"my-analysis", "3f9a", "my-analysis-3f9a.zip"},
		{"Has Spaces/and\"quotes", id, "Has-Spaces-and-quotes-3f9a2c1.zip"},
		{"", id, "project-3f9a2c1.zip"},
	} {
		if got := ArchiveName(c.project, c.id); got != c.want {
			t.Errorf("ArchiveName(%q, %q) = %q, want %q", c.project, c.id, got, c.want)
		}
	}
}

func writeArchive(t *testing.T, manifest, lock string, created time.Time) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteArchive(&buf, manifest, lock, created); err != nil {
		t.Fatalf("WriteArchive: %v", err)
	}
	return buf.Bytes()
}

func TestWriteArchive(t *testing.T) {
	manifest := "[workspace]\nname = \"demo\"\n"
	lock := readFixture(t, "v7-pixi-0.82.1")
	created := time.Date(2026, 12, 11, 15, 4, 5, 123456789, time.UTC)

	first := writeArchive(t, manifest, lock, created)
	// The same instant in another time zone, written again, gives the
	// same bytes.
	tokyo := time.FixedZone("JST", 9*60*60)
	if again := writeArchive(t, manifest, lock, created.In(tokyo)); !bytes.Equal(first, again) {
		t.Fatal("the same inputs gave different archives")
	}
	if other := writeArchive(t, manifest, lock, created.Add(time.Hour)); bytes.Equal(first, other) {
		t.Error("a different creation time gave the same archive")
	}

	r, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ name, content string }{{"pixi.toml", manifest}, {"pixi.lock", lock}}
	if len(r.File) != len(want) {
		t.Fatalf("%d entries, want %d", len(r.File), len(want))
	}
	for i, f := range r.File {
		if f.Name != want[i].name {
			t.Errorf("entry %d is %q, want %q", i, f.Name, want[i].name)
		}
		if !f.Modified.Equal(created.Truncate(time.Second)) {
			t.Errorf("%s: modified %v, want %v", f.Name, f.Modified, created)
		}
		if f.Mode().Perm() != 0o644 || f.Method != zip.Deflate {
			t.Errorf("%s: mode %v, method %d", f.Name, f.Mode(), f.Method)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want[i].content {
			t.Errorf("%s: content differs", f.Name)
		}
	}
}

func TestWriteArchiveWithoutLock(t *testing.T) {
	data := writeArchive(t, "[workspace]\n", "", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.File) != 1 || r.File[0].Name != "pixi.toml" {
		t.Errorf("entries %v, want pixi.toml only", r.File)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestWriteArchiveWriteError(t *testing.T) {
	if err := WriteArchive(failingWriter{}, "[workspace]\n", "version: 7\n", time.Now()); err == nil {
		t.Error("want the writer's error")
	}
}
