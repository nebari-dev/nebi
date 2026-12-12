package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
)

// ImportServerProjectRequest asks for an import of a project on the
// connected server as a new local project.
type ImportServerProjectRequest struct {
	// ServerProjectID is the project's ID on the connected server.
	ServerProjectID string
	// Name is the local project name. It is required. It need not be the
	// server project's name.
	Name string
	// Path is the project directory. Empty means the default path.
	Path string
	// Version is the version written to the project directory, and
	// installed with Install: a version ID of the line, a unique prefix of
	// one, or a server tag. Empty, or "latest", means the server's latest.
	Version string
	// Install installs that version once the line is recorded.
	Install bool
}

// ImportServerProject imports a project of the connected server as a new
// local project, linked to it (https://github.com/nebari-dev/nebi/issues/734,
// "Import"). It mirrors registry.ImportProject.
//
// The call checks that there is a connection (ErrNotConnected, and the
// other errors of the stored connection), that ServerProjectID is a server
// project ID (ErrServerProjectNotFound, as GetServerProject answers for one
// that is not a UUID), and the name and the path with the rules of project
// create (local.ErrInvalidName, local.ErrNameTaken, local.ErrInvalidPath,
// local.ErrPathTaken, local.ErrPathNotEmpty, local.ErrProtectedPath). It
// makes no request to the server. Then it reserves the project, which reads
// as creating, and returns it with its job, of type jobs.TypeServerImport.
// Nothing refuses a server project that this machine imported already:
// each import makes another local project, with its own link and its own
// copy of the line (assumption 39).
//
// The job, through local.ImportProject:
//
//  1. Reads the project (GET /projects/{id}, which updates its row in the
//     copy of the server project list), then its tags, its publication
//     records and its line, every page of each, checked as a refresh
//     checks them (readServer). The line is what the server had when it
//     was read: a version pushed during the import is not in it, and the
//     next refresh of the project brings it.
//  2. Resolves Version against that line, and fails with local.ErrNotFound
//     when it names no version of it, local.ErrAmbiguousVersion for a
//     prefix of several and local.ErrInvalidRequest for a prefix that is
//     too short, before any file is fetched.
//  3. Fetches each version with its files, the first first, checks the
//     files against the version's ID and content hash (ErrVersionRejected),
//     and records the version as it arrives, with the ID, base, author,
//     description and creation time the server holds, and origin pulled.
//     It holds the files of one version at a time.
//  4. Writes the pixi.toml and pixi.lock of that version into the project
//     directory and checks the lock (local.ErrLockStale).
//  5. Ends the import in one transaction: the working copy version, the
//     link (the connection's URL, the server project's ID and name, the
//     server's latest version and when the line was read), the copy of
//     the line, the server's tags with a local tag on the same version for
//     each, recorded as agreed, and the publication records. Right after
//     it, the project reads as in sync with no request to the server, and
//     a refresh, push or pull behaves as on any linked project.
//  6. With Install, installs the version written to the directory.
//
// Before step 5 commits, a failure or a cancel, and a crash through
// local.RecoverImports, leaves nothing behind: no project, no version, no
// tag, no link, no copy and no file or directory nebi created. An install
// that fails or is cancelled after it keeps the project, linked, in
// local.StateInstallFailed. Failures inside the job are the job's error:
// ErrServerProjectNotFound when the server answers that the project does
// not exist, ErrForbidden when the user cannot view it (only an answer in
// the server's own error shape counts: a 404 or 403 from a proxy is the
// *ServerError it is), ErrNotConnected when the connection was removed or
// replaced by one to another server, ErrAuthExpired, ErrUnreachable,
// ErrUnsupportedServer for an answer the spec rules out (a line that is not
// one chain among them), and ErrVersionRejected.
//
// The import sends nothing to the server. Once step 5 has committed, and
// before the install of step 6, the job refreshes the server project list
// (assumption 36); a failure of that refresh is written to the job's log
// and does not fail the import. An import that fails does not refresh it.
func (s *Service) ImportServerProject(ctx context.Context, req ImportServerProjectRequest) (*local.Project, *jobs.Job, error) {
	if s.local == nil {
		return nil, nil, errNoLocal
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, nil, err
	}
	parsed, err := uuid.Parse(req.ServerProjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %.64q is not a server project ID", ErrServerProjectNotFound, req.ServerProjectID)
	}
	imp := &serverImport{s: s, url: c.conn.URL, serverProjectID: parsed.String(), ref: req.Version}
	return s.local.ImportProject(ctx, local.ImportRequest{
		Name:      req.Name,
		Path:      req.Path,
		JobType:   jobs.TypeServerImport,
		Install:   req.Install,
		FetchLine: imp.fetchLine,
		Completed: imp.complete,
		Ended:     imp.ended,
	})
}

// serverImport is one import job: what ImportServerProject asked for, and
// what fetchLine read for complete, which runs after it in the same job.
type serverImport struct {
	s *Service
	// url is the connection's URL when the import was asked for. The job
	// imports from nowhere else, and the link is to it.
	url             string
	serverProjectID string
	// ref names the version to write to the project directory
	// (ImportServerProjectRequest.Version).
	ref string

	// name is the server project's name, as read.
	name string
	// read is the line, without files, the tags and the publication
	// records, as read.
	read *serverRead
}

// fetchLine is the import's local.ImportRequest.FetchLine: steps 1 to 3 of
// ImportServerProject. It returns the ID of the version to write to the
// project directory.
func (imp *serverImport) fetchLine(ctx context.Context, log io.Writer, record func(local.PulledVersion) error) (string, error) {
	s := imp.s
	c, err := s.connected(ctx)
	if err != nil {
		return "", err
	}
	if c.conn.URL != imp.url {
		return "", fmt.Errorf("%w: the connection changed after the import was asked for", ErrNotConnected)
	}
	proj, err := s.getServerProject(ctx, c, imp.serverProjectID)
	if err != nil {
		return "", err
	}
	imp.name = proj.Name
	fmt.Fprintf(log, "importing project %s from %s\n", proj.Name, c.host)

	read, err := s.readServer(ctx, c, &ProjectLink{ServerProjectID: imp.serverProjectID}, nil)
	if err != nil {
		return "", importError(c, imp.serverProjectID, err)
	}
	if len(read.versions) == 0 {
		return "", fmt.Errorf("%w: %s listed project %s with no versions", ErrUnsupportedServer, c.host, proj.Name)
	}
	// The copy of a line is one chain from its first version; applyLine
	// checks it again when the import ends, but a line that is not one
	// fails here, before any file is fetched.
	if err := checkChain(read.versions); err != nil {
		return "", err
	}
	checkout, err := resolveImportRef(read, imp.ref)
	if err != nil {
		return "", err
	}

	for i, sv := range read.versions {
		resp, err := c.api.GetVersionWithResponse(ctx, imp.serverProjectID, sv.ID)
		got, err := decoded(c, resp, err, func() *serverapi.VersionWithFiles { return resp.JSON200 })
		if err != nil {
			return "", importError(c, imp.serverProjectID, err)
		}
		if err := checkFiles(sv, got); err != nil {
			return "", err
		}
		sv.Manifest, sv.Lock = got.Manifest, got.Lock
		if err := record(pulledVersionOf(sv)); err != nil {
			return "", rejectedHere(err)
		}
		fmt.Fprintf(log, "pulled version %s (%d of %d)\n", local.ShortID(sv.ID), i+1, len(read.versions))
	}
	imp.read = read
	return checkout, nil
}

// ended is the import's local.ImportRequest.Ended: once the import has
// ended, it refreshes the server project list (assumption 36 of
// https://github.com/nebari-dev/nebi/issues/734), which then lists the new
// local project. The import does not depend on it: sdk/local writes its
// error to the job's log.
func (imp *serverImport) ended(ctx context.Context, _ uuid.UUID, _ io.Writer) error {
	if err := imp.s.refreshProjects(ctx); err != nil {
		return fmt.Errorf("the server project list was not refreshed: %w", err)
	}
	return nil
}

// complete is the import's local.ImportRequest.Completed: step 5 of
// ImportServerProject, in the transaction that ends the import. The link is
// made here, with the project, so nothing else can have written its copy:
// it is filled from the read with no claim (see "Writing the copy" in
// link.go).
func (imp *serverImport) complete(tx *gorm.DB, projectID uuid.UUID, versionIDs []string, log io.Writer) error {
	read := imp.read
	if read == nil {
		return errors.New("the import ended before its line was read")
	}
	line := make([]string, len(read.versions))
	for i, v := range read.versions {
		line[i] = v.ID
	}
	if !slices.Equal(versionIDs, line) {
		return fmt.Errorf("the import recorded %d versions, and the server's line has %d", len(versionIDs), len(line))
	}
	now := imp.s.now()
	link, err := createLink(tx, newLink{ProjectID: projectID, ServerURL: imp.url, ServerProjectID: imp.serverProjectID, ServerProjectName: imp.name}, now)
	if err != nil {
		return err
	}
	if _, err := applyLine(tx, link, nil, read.versions); err != nil {
		return err
	}
	// A local tag for each server tag, so replaceTags records each as
	// agreed: both sides have it on the same version.
	if err := local.TagImportedVersions(tx, projectID, read.tags); err != nil {
		return err
	}
	if err := replaceTags(tx, link, read.tags); err != nil {
		return err
	}
	if err := replacePublications(tx, link.ID, read.pubs); err != nil {
		return err
	}
	if err := markRead(tx, link, now); err != nil {
		return err
	}
	fmt.Fprintf(log, "linked to project %s with %s, %s and %s\n",
		imp.name, counted(len(read.versions), "version"), counted(len(read.tags), "tag"), counted(len(read.pubs), "publication record"))
	return nil
}

// counted is n and noun, in the plural unless n is 1.
func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// resolveImportRef returns the ID of the version of the line read that ref
// names: the latest for "" or "latest", then a version ID, a server tag,
// and a unique prefix of at least minPrefixLength characters of a version
// ID, as a pull resolves a version.
func resolveImportRef(read *serverRead, ref string) (string, error) {
	line := read.versions
	if ref == "" || ref == local.LatestTag {
		return line[len(line)-1].ID, nil
	}
	lower := strings.ToLower(ref)
	for _, v := range line {
		if v.ID == lower {
			return v.ID, nil
		}
	}
	if id, ok := read.tags[ref]; ok {
		return id, nil
	}
	if !hexPattern.MatchString(lower) {
		return "", fmt.Errorf("%w: no tag or version %q in the server's line", local.ErrNotFound, ref)
	}
	if len(lower) < minPrefixLength {
		return "", fmt.Errorf("%w: %q is too short: use at least %d characters of a version ID", local.ErrInvalidRequest, ref, minPrefixLength)
	}
	var matches []string
	for _, v := range line {
		if strings.HasPrefix(v.ID, lower) {
			matches = append(matches, v.ID)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("%w: no tag or version %q in the server's line", local.ErrNotFound, ref)
	case 1:
		return matches[0], nil
	}
	return "", fmt.Errorf("%w: %q matches more than one version of the server's line; use more characters", local.ErrAmbiguousVersion, ref)
}

// importError maps the server's refusal of a read of the project an import
// reads. An import has no link to mark (see linkError), so it only names
// the error: the server's answer that the project does not exist is
// ErrServerProjectNotFound, and that the user cannot view it ErrForbidden.
// Only an answer in the server's error shape counts: a 404 or a 403 from a
// proxy says nothing about the project. A 404 that names a version is
// about the version, and is returned as it is, as is every other error.
func importError(c *apiClient, serverProjectID string, err error) error {
	var se *ServerError
	if !errors.As(err, &se) || !se.fromBody {
		return err
	}
	switch {
	case se.Status == http.StatusNotFound && se.Code == string(serverapi.ErrorCodeNotFound) && se.Details["version_id"] == nil:
		return fmt.Errorf("%w: %s: project %s", ErrServerProjectNotFound, c.host, serverProjectID)
	case se.Status == http.StatusForbidden && se.Code == string(serverapi.ErrorCodeForbidden):
		return fmt.Errorf("%w: %s: project %s", ErrForbidden, c.host, serverProjectID)
	}
	return err
}
