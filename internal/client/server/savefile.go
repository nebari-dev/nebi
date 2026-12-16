package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// FileSaver shows the operating system's save dialog. The desktop app
// implements it with its native dialog; nebi-web has none, because there a
// download is a link the browser saves. The client UI asks
// GET /capabilities which of the two a download button does
// (assumption 42 of https://github.com/nebari-dev/nebi/issues/740).
type FileSaver interface {
	// ChooseSaveFile shows the dialog, offering name as the file name, and
	// returns the absolute path the user chose, or "" with a nil error when
	// the user cancels. The dialog asks before it lets the user choose a
	// file that exists.
	ChooseSaveFile(ctx context.Context, name string) (string, error)
}

// saveContent is what POST /desktop/save-file saves: the name the dialog
// offers, and the bytes, read once the user has chosen where.
type saveContent struct {
	name string
	read func() ([]byte, error)
}

// saveFile godoc
//
//	@Summary		Save a version's archive or a job's log with the native dialog
//	@Description	Shows the desktop app's native save dialog and writes the file to the path the user chooses, so the bytes never pass through the page. kind version_archive saves what GET /projects/{id}/versions/{version}/archive serves, and offers the name its Content-Disposition gives, <project>-<short version ID>.zip. kind job_log saves what GET /jobs/{id}/logs serves, and offers <project>-<type>-<short job ID>.log. What to save is checked before the dialog shows, so an unknown project, version or job is refused without one. A job's log is read once the user has chosen the path, so it holds what the job wrote until then.
//	@Description
//	@Description	The file is written to a temporary file in the chosen folder and renamed over the chosen path once complete: a failed save leaves no partial file and the file that was there unchanged. A file at the path is replaced, as the dialog confirmed; a symbolic link there is replaced by the file, and what it pointed to is left as it was.
//	@Description
//	@Description	Answers 204 when the user cancels, and 404 save_file_unavailable when this process has no save dialog (nebi-web, where a download is a link); GET /capabilities reports save_file.
//	@Tags			desktop
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.SaveFileRequest	true	"What to save"
//	@Success		200		{object}	api.SaveFileResponse
//	@Success		204		"The user cancelled the dialog"
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"save_file_unavailable; not_found: the project, or no version or tag matches version; unknown_job: the runner does not have the job"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions; files_not_fetched: the version is on the server only and no refresh has fetched its files yet"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: kind is not version_archive or job_log, a field the kind needs is missing or one it does not use is set, or the version prefix is shorter than 4 characters; invalid_path, with path in details: the chosen path cannot be written, such as a folder or a folder the user cannot write to, and the message says why"
//	@Failure		503		{object}	api.ErrorResponse	"window_not_ready: the window has closed"
//	@Router			/desktop/save-file [post]
func (s *server) saveFile(w http.ResponseWriter, r *http.Request) error {
	if s.opts.FileSaver == nil {
		return &Error{Status: http.StatusNotFound, Code: api.CodeSaveFileUnavailable,
			Message: "this process has no save dialog; only the desktop app has one, and in a browser a download is a link"}
	}
	var req api.SaveFileRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	content, err := s.saveContent(r.Context(), req)
	if err != nil {
		return err
	}
	path, err := s.opts.FileSaver.ChooseSaveFile(r.Context(), content.name)
	if err != nil {
		return err
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	data, err := content.read()
	if err != nil {
		return err
	}
	if err := writeFileReplacing(path, data); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, api.SaveFileResponse{Path: path, SizeBytes: int64(len(data))})
	return nil
}

// saveContent checks the request and finds what it names.
func (s *server) saveContent(ctx context.Context, req api.SaveFileRequest) (saveContent, error) {
	unused := func(field, value string) error {
		if value == "" {
			return nil
		}
		return fmt.Errorf("%w: %s is not used to save a %s", local.ErrInvalidRequest, field, req.Kind)
	}
	required := func(field, value string) error {
		if value != "" {
			return nil
		}
		return fmt.Errorf("%w: %s is required to save a %s", local.ErrInvalidRequest, field, req.Kind)
	}
	switch req.Kind {
	case api.SaveVersionArchive:
		if err := cmp.Or(required("project_id", req.ProjectID), required("version", req.Version), unused("job_id", req.JobID)); err != nil {
			return saveContent{}, err
		}
		id, err := parseID(req.ProjectID, local.ErrNotFound, "project")
		if err != nil {
			return saveContent{}, err
		}
		f, err := s.opts.Server.GetVersionFiles(ctx, id, req.Version)
		if err != nil {
			return saveContent{}, err
		}
		return saveContent{
			name: apiconv.VersionArchiveName(f),
			read: func() ([]byte, error) {
				var buf bytes.Buffer
				if err := artifact.WriteArchive(&buf, f.Manifest, f.Lock, f.CreatedAt); err != nil {
					return nil, err
				}
				return buf.Bytes(), nil
			},
		}, nil
	case api.SaveJobLog:
		if err := cmp.Or(required("job_id", req.JobID), unused("project_id", req.ProjectID), unused("version", req.Version)); err != nil {
			return saveContent{}, err
		}
		id, err := parseJobID(req.JobID)
		if err != nil {
			return saveContent{}, err
		}
		j, err := s.opts.Jobs.Get(id)
		if err != nil {
			return saveContent{}, err
		}
		return saveContent{
			name: apiconv.JobLogName(j, s.projectName(ctx, j.ProjectID)),
			read: func() ([]byte, error) { return s.opts.Jobs.Logs(id) },
		}, nil
	default:
		return saveContent{}, fmt.Errorf("%w: kind %q: use %s or %s", local.ErrInvalidRequest, req.Kind, api.SaveVersionArchive, api.SaveJobLog)
	}
}

// projectName is the project's name, or "" when it is gone or cannot be
// read: the name is only part of a file name.
func (s *server) projectName(ctx context.Context, id uuid.UUID) string {
	names, err := s.opts.Service.ProjectNames(ctx, []uuid.UUID{id})
	if err != nil {
		s.opts.Logger.Warn("jobs: reading a project name", "error", err)
	}
	return names[id]
}

// writeFileReplacing writes data to path, which the user chose in a save
// dialog that confirmed replacing a file there. It writes a temporary file
// in the same folder and renames it over path once it is complete and
// synced, so a failure leaves no partial file and the old file unchanged.
// The rename replaces a symbolic link at path rather than writing through
// it. A file that is replaced keeps its permissions; a new one gets the
// permissions a new file gets in that folder (0666 less the umask).
//
// Every failure is an *Error with code invalid_path: the path is where the
// user chose to save, and the message says why it could not be written.
func writeFileReplacing(path string, data []byte) (err error) {
	fail := func(why error) error {
		return &Error{Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidPath,
			Message: fmt.Sprintf("cannot save to %s: %v", path, why), Details: map[string]any{"path": path}}
	}
	if !filepath.IsAbs(path) {
		return fail(errors.New("the path is not absolute"))
	}
	perm, keepPerm := fs.FileMode(0o666), false
	switch fi, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fail(err)
	case fi.IsDir():
		return fail(errors.New("it is a folder"))
	case fi.Mode().IsRegular():
		perm, keepPerm = fi.Mode().Perm(), true
	case fi.Mode()&fs.ModeSymlink != 0:
		// Replaced by the file; what it points to is left alone.
	default:
		return fail(errors.New("it is not a regular file"))
	}

	tmp, err := createTemp(filepath.Dir(path), perm)
	if err != nil {
		return fail(err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if keepPerm {
		// The umask may have taken bits off at create.
		if err := tmp.Chmod(perm); err != nil {
			return fail(err)
		}
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		return fail(err)
	}
	if err := renameFile(tmp.Name(), path); err != nil {
		return fail(err)
	}
	return nil
}

// renameFile is os.Rename. Tests replace it to make the last step of a
// save fail, after the temporary file is written.
var renameFile = os.Rename

// createTemp creates a new hidden file in dir with perm, before the umask.
// os.CreateTemp would create it 0600.
func createTemp(dir string, perm fs.FileMode) (*os.File, error) {
	for range 10 {
		name := filepath.Join(dir, ".nebi-save-"+rand.Text()[:12]+".tmp")
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, errors.New("no free temporary file name")
}
