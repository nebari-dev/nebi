package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// fakeSaver stands in for the desktop app's save dialog: it records the
// names it offered and answers path, or err.
type fakeSaver struct {
	mu      sync.Mutex
	offered []string
	path    string
	err     error
}

func (s *fakeSaver) ChooseSaveFile(_ context.Context, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offered = append(s.offered, name)
	return s.path, s.err
}

func (s *fakeSaver) shown() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.offered...)
}

func saveFileRequest(h http.Handler, body string) *httptest.ResponseRecorder {
	return do(h, http.MethodPost, api.Prefix+"/desktop/save-file", withBody(body))
}

// dispositionName is the file name of a response's Content-Disposition.
func dispositionName(t *testing.T, h http.Header) string {
	t.Helper()
	disposition, params, err := mime.ParseMediaType(h.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" {
		t.Fatalf("Content-Disposition %q: %v", h.Get("Content-Disposition"), err)
	}
	return params["filename"]
}

// nebi-web has no save dialog: the capability says so and the route
// refuses, as POST /desktop/pick-folder does without a folder picker. The
// desktop app has one.
func TestSaveFileCapability(t *testing.T) {
	h := newHandler(t, testOptions(t))
	caps := decodeResponse[api.CapabilitiesResponse](t, do(h, http.MethodGet, api.Prefix+"/capabilities"), http.StatusOK)
	if caps.SaveFile {
		t.Fatal("save_file is true without a save dialog")
	}
	body := wantError(t, saveFileRequest(h, `{"kind":"job_log","job_id":"`+uuid.NewString()+`"}`), http.StatusNotFound, api.CodeSaveFileUnavailable)
	if !strings.Contains(body.Message, "only the desktop app") {
		t.Errorf("message %q", body.Message)
	}

	opts := testOptions(t)
	opts.FileSaver = &fakeSaver{}
	caps = decodeResponse[api.CapabilitiesResponse](t, do(newHandler(t, opts), http.MethodGet, api.Prefix+"/capabilities"), http.StatusOK)
	if !caps.SaveFile {
		t.Fatal("save_file is false with a save dialog")
	}
}

// A version's archive is saved with the bytes and the name the archive
// route gives, for every way of naming the version.
func TestSaveFileVersionArchive(t *testing.T) {
	e := newEnvEnv(t)
	saver := &fakeSaver{}
	e.opts.FileSaver = saver
	e.h = newHandler(t, e.opts)
	p := e.createProject(t, "saved")
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	v := e.recordFiles(t, p, manifest, lock, "v1")

	download := do(e.h, http.MethodGet, archiveURL(p.ID, "v1"))
	want, wantName := download.Body.Bytes(), dispositionName(t, download.Header())

	for i, ref := range []string{"v1", "latest", v.ID, v.ID[:5]} {
		saver.path = filepath.Join(t.TempDir(), "chosen.zip")
		rec := saveFileRequest(e.h, `{"kind":"version_archive","project_id":"`+p.ID.String()+`","version":"`+ref+`"}`)
		got := decodeResponse[api.SaveFileResponse](t, rec, http.StatusOK)
		if got.Path != saver.path || got.SizeBytes != int64(len(want)) {
			t.Fatalf("%s: response %+v, want %s and %d bytes", ref, got, saver.path, len(want))
		}
		data, err := os.ReadFile(saver.path)
		if err != nil || !bytes.Equal(data, want) {
			t.Fatalf("%s: the saved file differs from the download (%v)", ref, err)
		}
		if offered := saver.shown(); len(offered) != i+1 || offered[i] != wantName {
			t.Fatalf("%s: the dialog offered %v, want %s", ref, offered, wantName)
		}
		wantNoTempFiles(t, filepath.Dir(saver.path))
	}
}

// A job's log is saved with the bytes GET /jobs/{id}/logs answers, under
// the name its Content-Disposition gives, also once the project is gone.
func TestSaveFileJobLog(t *testing.T) {
	e := newJobEnv(t)
	saver := &fakeSaver{}
	e.opts.FileSaver = saver
	e.h = newHandler(t, e.opts)
	p := e.createProject(t, "logged")
	output := "solving\rdone\n\xff not UTF-8\n"
	write := func(_ context.Context, log io.Writer) error {
		io.WriteString(log, output)
		return nil
	}
	named := e.submit(t, p.ID, jobs.TypeInstall, write)
	gone := e.submit(t, uuid.New(), jobs.TypeUninstall, write)
	e.wait(t, named.ID)
	e.wait(t, gone.ID)

	for _, tt := range []struct {
		job  jobs.Job
		name string
	}{
		{named, "logged-install-" + named.ID.String()[:8] + ".log"},
		{gone, "job-uninstall-" + gone.ID.String()[:8] + ".log"},
	} {
		download := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+tt.job.ID.String()+"/logs")
		if got := dispositionName(t, download.Header()); got != tt.name {
			t.Fatalf("GET logs names the file %q, want %q", got, tt.name)
		}
		saver.path = filepath.Join(t.TempDir(), "chosen.log")
		got := decodeResponse[api.SaveFileResponse](t, saveFileRequest(e.h, `{"kind":"job_log","job_id":"`+tt.job.ID.String()+`"}`), http.StatusOK)
		if got.Path != saver.path || got.SizeBytes != int64(len(output)) {
			t.Fatalf("response %+v", got)
		}
		data, err := os.ReadFile(saver.path)
		if err != nil || !bytes.Equal(data, download.Body.Bytes()) || string(data) != output {
			t.Fatalf("saved %q (%v), want %q", data, err, output)
		}
		if offered := saver.shown(); offered[len(offered)-1] != tt.name {
			t.Fatalf("the dialog offered %v, want %s", offered, tt.name)
		}
	}
}

// A log is read once the user has chosen where to save it: it holds what
// the job wrote while the dialog was open.
func TestSaveFileReadsLogAfterDialog(t *testing.T) {
	e := newJobEnv(t)
	steps := make(chan string)
	t.Cleanup(func() { close(steps) })
	j := e.submit(t, uuid.New(), jobs.TypeInstall, stepBody(steps))
	steps <- "before\n"
	dir := t.TempDir()
	e.opts.FileSaver = saverFunc(func() (string, error) {
		steps <- "during\n"
		steps <- "" // the body has written "during" once it takes the next step
		return filepath.Join(dir, "chosen.log"), nil
	})
	e.h = newHandler(t, e.opts)
	decodeResponse[api.SaveFileResponse](t, saveFileRequest(e.h, `{"kind":"job_log","job_id":"`+j.ID.String()+`"}`), http.StatusOK)
	if data, _ := os.ReadFile(filepath.Join(dir, "chosen.log")); string(data) != "before\nduring\n" {
		t.Fatalf("saved %q", data)
	}
}

type saverFunc func() (string, error)

func (f saverFunc) ChooseSaveFile(context.Context, string) (string, error) { return f() }

// A cancelled dialog answers 204 and writes nothing.
func TestSaveFileCancelled(t *testing.T) {
	e := newJobEnv(t)
	saver := &fakeSaver{}
	e.opts.FileSaver = saver
	e.h = newHandler(t, e.opts)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	e.wait(t, j.ID)
	rec := saveFileRequest(e.h, `{"kind":"job_log","job_id":"`+j.ID.String()+`"}`)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || len(saver.shown()) != 1 {
		t.Fatalf("cancelled save = %d %q, dialog shown %v", rec.Code, rec.Body, saver.shown())
	}
}

// Every refusal comes before the dialog, which is never shown for a
// request that names nothing to save.
func TestSaveFileRefusals(t *testing.T) {
	e := newEnvEnv(t)
	saver := &fakeSaver{path: filepath.Join(t.TempDir(), "never")}
	e.opts.FileSaver = saver
	e.h = newHandler(t, e.opts)
	p := e.createProject(t, "refused")
	pid := p.ID.String()

	for _, tt := range []struct {
		body   string
		status int
		code   string
	}{
		{`not json`, http.StatusBadRequest, api.CodeInvalidBody},
		{`{"kind":"job_log","job_id":"` + uuid.NewString() + `","extra":1}`, http.StatusBadRequest, api.CodeInvalidBody},
		{`{}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"installer"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"version_archive","version":"latest"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"version_archive","project_id":"` + pid + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"version_archive","project_id":"` + pid + `","version":"latest","job_id":"` + uuid.NewString() + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"version_archive","project_id":"` + pid + `","version":"abc"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"version_archive","project_id":"` + pid + `","version":"nosuch"}`, http.StatusNotFound, api.CodeNotFound},
		{`{"kind":"version_archive","project_id":"` + uuid.NewString() + `","version":"latest"}`, http.StatusNotFound, api.CodeNotFound},
		{`{"kind":"version_archive","project_id":"not-a-uuid","version":"latest"}`, http.StatusNotFound, api.CodeNotFound},
		{`{"kind":"job_log"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"job_log","job_id":"` + uuid.NewString() + `","project_id":"` + pid + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"job_log","job_id":"` + uuid.NewString() + `","version":"latest"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{`{"kind":"job_log","job_id":"` + uuid.NewString() + `"}`, http.StatusNotFound, api.CodeUnknownJob},
		{`{"kind":"job_log","job_id":"not-a-uuid"}`, http.StatusNotFound, api.CodeUnknownJob},
	} {
		t.Run(tt.body, func(t *testing.T) {
			wantError(t, saveFileRequest(e.h, tt.body), tt.status, tt.code)
		})
	}
	if shown := saver.shown(); len(shown) != 0 {
		t.Fatalf("the dialog was shown for a refused request: %v", shown)
	}
	if _, err := os.Stat(saver.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused request wrote a file: %v", err)
	}
}

// A dialog that fails answers its error: window_not_ready as it is, and
// anything else as a 500 that does not leak its message.
func TestSaveFileDialogFails(t *testing.T) {
	e := newJobEnv(t)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	e.wait(t, j.ID)
	body := `{"kind":"job_log","job_id":"` + j.ID.String() + `"}`

	e.opts.FileSaver = &fakeSaver{err: &Error{Status: http.StatusServiceUnavailable, Code: api.CodeWindowNotReady, Message: "the desktop window is not open"}}
	wantError(t, saveFileRequest(newHandler(t, e.opts), body), http.StatusServiceUnavailable, api.CodeWindowNotReady)

	e.opts.FileSaver = &fakeSaver{err: errors.New("secret internal detail")}
	rec := saveFileRequest(newHandler(t, e.opts), body)
	wantError(t, rec, http.StatusInternalServerError, api.CodeInternal)
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("the error leaks: %s", rec.Body)
	}
}

// A path the dialog chose that cannot be written is invalid_path, and
// leaves the folder as it was.
func TestSaveFileUnwritablePath(t *testing.T) {
	e := newJobEnv(t)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, func(_ context.Context, log io.Writer) error {
		io.WriteString(log, "output\n")
		return nil
	})
	e.wait(t, j.ID)
	body := `{"kind":"job_log","job_id":"` + j.ID.String() + `"}`

	dir := t.TempDir()
	e.opts.FileSaver = &fakeSaver{path: dir}
	got := wantError(t, saveFileRequest(newHandler(t, e.opts), body), http.StatusUnprocessableEntity, api.CodeInvalidPath)
	if got.Details["path"] != dir || !strings.Contains(got.Message, "it is a folder") {
		t.Fatalf("error %+v", got)
	}
	wantNoTempFiles(t, dir)

	e.opts.FileSaver = &fakeSaver{path: filepath.Join(dir, "missing", "chosen.log")}
	wantError(t, saveFileRequest(newHandler(t, e.opts), body), http.StatusUnprocessableEntity, api.CodeInvalidPath)
}

// writeFileReplacing replaces a file that exists, keeping its permissions,
// and gives a new file the permissions of a new file.
func TestWriteFileReplacing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")
	if err := writeFileReplacing(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileReplacing(path, []byte("second")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "second" {
		t.Fatalf("read %q, %v", data, err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
			t.Errorf("the replaced file has mode %v, want 0600 kept", fi.Mode().Perm())
		}
	}
	wantNoTempFiles(t, dir)

	if err := writeFileReplacing("relative.log", []byte("x")); err == nil {
		t.Fatal("a relative path was written")
	}
}

// A symbolic link at the chosen path is replaced by the file: the file it
// points to is not written through it.
func TestWriteFileReplacingSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.log")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := writeFileReplacing(link, []byte("saved")); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep me" {
		t.Fatalf("the link's target was written: %q", data)
	}
	fi, err := os.Lstat(link)
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatalf("the path is %v (%v), want a regular file", fi.Mode(), err)
	}
	if data, _ := os.ReadFile(link); string(data) != "saved" {
		t.Fatalf("the file holds %q", data)
	}
}

// A write that fails leaves the old file unchanged and no partial file.
func TestWriteFileReplacingFailureLeavesNothing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder the test cannot write to")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	err := writeFileReplacing(path, []byte("new"))
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != api.CodeInvalidPath || apiErr.Details["path"] != path {
		t.Fatalf("err = %v, want invalid_path", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "old" {
		t.Fatalf("the old file holds %q", data)
	}
	wantNoTempFiles(t, dir)
}

// A save that fails after the temporary file is written, here in the
// rename over the old file, removes the temporary file and leaves the old
// file unchanged.
func TestWriteFileReplacingFailedRenameLeavesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var renamed string
	renameFile = func(from, _ string) error {
		renamed = from
		return errors.New("rename refused")
	}
	t.Cleanup(func() { renameFile = os.Rename })
	err := writeFileReplacing(path, []byte("new"))
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != api.CodeInvalidPath || apiErr.Details["path"] != path {
		t.Fatalf("err = %v, want invalid_path", err)
	}
	if filepath.Dir(renamed) != dir {
		t.Fatalf("the rename was of %q, not a temporary file in %s", renamed, dir)
	}
	if data, _ := os.ReadFile(path); string(data) != "old" {
		t.Fatalf("the old file holds %q", data)
	}
	wantNoTempFiles(t, dir)
}

// A replaced file keeps permission bits that the umask takes off a new
// file, such as group and other write in 0666.
func TestWriteFileReplacingKeepsWideMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out.log")
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := writeFileReplacing(path, []byte("second")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o666 {
		t.Errorf("the replaced file has mode %v, want 0666 kept", fi.Mode().Perm())
	}
}

// wantNoTempFiles fails t when a temporary file of a save is left in dir.
func wantNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".nebi-save-") {
			t.Fatalf("a temporary file is left: %s", e.Name())
		}
	}
}
