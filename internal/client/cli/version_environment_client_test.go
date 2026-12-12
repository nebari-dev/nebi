package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// archiveOwner is a client whose owner answers every archive request with
// the given Content-Disposition and Nebi-Version-Id, and a body.
func archiveOwner(disposition, versionID string) *Client {
	return NewClient("http://owner.invalid", testToken, &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		h := http.Header{"Content-Type": {"application/zip"}}
		if disposition != "" {
			h.Set("Content-Disposition", disposition)
		}

		if versionID != "" {
			h.Set(api.HeaderVersionID, versionID)
		}

		return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("PK\x03\x04 a zip")), Request: r}, nil
	})})
}

// The routed download takes the file name and the version ID from the
// owner's headers only when they have the form nebi gives them, and writes
// nothing otherwise.
func TestDownloadVersionArchiveChecksHeaders(t *testing.T) {
	t.Parallel()

	good := strings.Repeat("ab12", 16)

	for _, tt := range []struct {
		disposition, versionID string
		want                   error
	}{
		{`attachment; filename="` + "\x1b]0;pwned\a\x1b[2Jevil.zip" + `"`, good, errBadArchiveName},
		{`attachment; filename*=UTF-8''a%0Ab.zip`, good, errBadArchiveName},
		{`attachment; filename*=UTF-8''a%E2%80%AEpiz.exe`, good, errBadArchiveName},
		{`attachment; filename=".bashrc"`, good, errBadArchiveName},
		{`attachment; filename=".hidden.zip"`, good, errBadArchiveName},
		{`attachment; filename="-rf.zip"`, good, errBadArchiveName},
		{`attachment; filename="../demo-1234567.zip"`, good, errBadArchiveName},
		{`attachment; filename="demo-1234567.zip.sh"`, good, errBadArchiveName},
		{`attachment; filename="demo 1234567.zip"`, good, errBadArchiveName},
		{`attachment; filename="` + strings.Repeat("a", 252) + `.zip"`, good, errBadArchiveName},
		{`attachment`, good, errBadArchiveName},
		{"", good, errBadArchiveName},
		{`attachment; filename="demo-1234567.zip"`, "", errBadArchiveVersionID},
		{`attachment; filename="demo-1234567.zip"`, strings.ToUpper(good), errBadArchiveVersionID},
		{`attachment; filename="demo-1234567.zip"`, good[:63], errBadArchiveVersionID},
		{`attachment; filename="demo-1234567.zip"`, good + "0", errBadArchiveVersionID},
		{`attachment; filename="demo-1234567.zip"`, good[:62] + "\x1b[", errBadArchiveVersionID},
		{`attachment; filename="demo-1234567.zip"`, good, nil},
		{`attachment; filename="lock-fixture__v2.0_x-1234567.zip"`, good, nil},
	} {
		var w bytes.Buffer

		name, id, err := archiveOwner(tt.disposition, tt.versionID).DownloadVersionArchive(t.Context(), uuid.New(), "latest", &w)
		if !errors.Is(err, tt.want) {
			t.Errorf("%q, %q: error %v, want %v", tt.disposition, tt.versionID, err, tt.want)

			continue
		}

		if tt.want != nil {
			if w.Len() != 0 || name != "" || id != "" {
				t.Errorf("%q, %q: wrote %d bytes, returned %q, %q", tt.disposition, tt.versionID, w.Len(), name, id)
			}

			if strings.ContainsAny(err.Error(), "\x1b\a\n") {
				t.Errorf("the error prints a control: %q", err.Error())
			}

			continue
		}

		if w.String() != "PK\x03\x04 a zip" || id != good || !strings.HasSuffix(name, ".zip") {
			t.Errorf("%q: wrote %q, returned %q, %q", tt.disposition, w.String(), name, id)
		}
	}
}

// ownerArchive is a handle whose archive comes from an owner client.
type ownerArchive struct {
	handle
	owner *ownerAPI
}

func (o ownerArchive) WriteVersionArchive(ctx context.Context, id uuid.UUID, ref string, w io.Writer) (versionArchive, error) {
	return o.owner.WriteVersionArchive(ctx, id, ref, w)
}

// A download whose owner names a file nebi never gives an archive creates
// no file, under that name or any other.
func TestVersionDownloadRefusesOwnerFileName(t *testing.T) {
	setupCLI(t)
	createDemo(t, "demo")

	s, err := openHandle(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := s.close(); err != nil {
			t.Error(err)
		}
	}()

	dir := t.TempDir()
	t.Chdir(dir)

	for _, name := range []string{".bashrc", "\x1b[2Jevil.zip"} {
		owner := &ownerAPI{c: archiveOwner(`attachment; filename="`+name+`"`, strings.Repeat("a", 64))}

		err := runProjectVersionDownload(t.Context(), ownerArchive{s, owner}, "latest", []string{"demo"}, "")
		if !errors.Is(err, errBadArchiveName) {
			t.Errorf("%q: error %v, want errBadArchiveName", name, err)
		}

		wantNoPartialFiles(t, dir)

		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%q was created: %v", name, err)
		}
	}
}
