package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/contenthash"
)

// pageLimit is the size of the pages a refresh asks for: the most the
// spec allows, so a long line takes as few requests as it can.
const pageLimit = 500

// Refresh reads the server's line, tags and publication records of the
// project's link to the connected server, updates this machine's copy, and
// returns the project's sync state (see GetSync).
//
// The tags and the records are read first, then the line: after the last
// version of the copy when the server's line continues it, and whole when
// it does not; every list is read to its last page. What the spec rules
// out (a tag named "latest", a tag or a record on a version that is not
// in the line, a malformed ID) fails the refresh with
// ErrUnsupportedServer and changes nothing (see readServer). Then the
// copy is updated in one transaction: the line, where the server has each
// tag (with the tags both sides have on the same version recorded as
// agreed), and the publication records. A refresh that
// fails before that transaction changes nothing in the copy. The
// transaction commits only while nothing else (another refresh, here or in
// another process, or a push or a pull) wrote the copy since it was read
// before the server; otherwise the refresh reads the copy and the server
// again, at most maxRefreshAttempts times, and then fails with an error
// that says so (see "Writing the copy" in link.go). So an older answer of
// the server never replaces a newer one. Refreshes of one link in this
// process run one at a time.
//
// Then it fetches the pixi.toml and pixi.lock of each server version that
// is not on this machine and has none in the copy yet, the first first,
// one request and one transaction each, checking each version's ID against
// its files before storing them. A version whose files do not match fails
// the refresh with ErrVersionRejected. What was stored stays, and the next
// refresh fetches the rest.
//
// It returns ErrNotConnected, ErrAuthExpired and ErrUnreachable from the
// connection, local.ErrNotFound for an unknown project, ErrNotLinked when
// the project has no link on the connected server, and
// ErrServerProjectGone or ErrForbidden when the server answers that the
// project does not exist or that the user cannot view it; the link is then
// marked gone or denied and the copy kept. Another refusal of the server
// is a *ServerError. It writes no file.
func (s *Service) Refresh(ctx context.Context, projectID uuid.UUID) (*ProjectSync, error) {
	if s.local == nil {
		return nil, errNoLocal
	}
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	link, err := s.activeLink(ctx, c, projectID)
	if err != nil {
		return nil, err
	}
	if err := s.refreshLink(ctx, c, link); err != nil {
		return nil, err
	}
	return s.GetSync(ctx, projectID)
}

// activeLink returns the project's link to the server of c, the client
// for the stored connection. It returns local.ErrNotFound for an unknown
// project and ErrNotLinked when the project has no such link. It reads the
// project and the link in one transaction: a delete of the project, which
// deletes its links in its own transaction, cannot fall between the two
// reads and make a deleted project read as one that is not linked.
func (s *Service) activeLink(ctx context.Context, c *apiClient, projectID uuid.UUID) (*ProjectLink, error) {
	var link *ProjectLink
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var projects int64
		if err := tx.Model(&local.Project{}).Where("id = ?", projectID).Count(&projects).Error; err != nil {
			return fmt.Errorf("checking project %s: %w", projectID, err)
		}
		if projects == 0 {
			return fmt.Errorf("%w: project %s", local.ErrNotFound, projectID)
		}
		var err error
		if link, err = linkOn(tx, projectID, c.conn.URL); err != nil {
			return err
		}
		if link == nil {
			return fmt.Errorf("%w: %s", ErrNotLinked, c.host)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return link, nil
}

// serverRead is what a refresh read from the server, before it updates
// the copy.
type serverRead struct {
	// after is the version of the copy the versions follow; nil when the
	// whole line was read.
	after    *string
	versions []ServerVersion
	tags     map[string]string
	pubs     []ServerPublication
}

// refreshLink is Refresh for one link, with c the client for its server.
// It holds the link's lock in this process while it runs (lockLink), and
// commits what it read only while nothing else wrote the copy since
// (claimCopy). When something did, it reads the copy and the server again,
// at most maxRefreshAttempts times in all. link is updated to the link as
// committed.
func (s *Service) refreshLink(ctx context.Context, c *apiClient, link *ProjectLink) error {
	unlock, err := s.lockLink(ctx, link.ID)
	if err != nil {
		return err
	}
	defer unlock()
	for attempt := 1; ; attempt++ {
		err = s.refreshOnce(ctx, c, link)
		if err == nil {
			break
		}
		if !errors.Is(err, errCopyChanged) || attempt == maxRefreshAttempts {
			if errors.Is(err, errCopyChanged) {
				return fmt.Errorf("%w (%d reads of the server in a row); refresh again", err, attempt)
			}
			return err
		}
	}
	return s.linkError(ctx, link, s.fetchFiles(ctx, c, link))
}

// refreshOnce reads the link and its copy, then the server, and commits
// what it read when the copy has not changed meanwhile; errCopyChanged
// when it has.
func (s *Service) refreshOnce(ctx context.Context, c *apiClient, link *ProjectLink) error {
	var line []ServerVersion
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := linkByID(tx, link.ID)
		if err != nil {
			return err
		}
		if current == nil {
			return linkRemoved(tx, link.ProjectID)
		}
		*link = *current
		line, err = copyLine(tx, link.ID)
		return err
	})
	if err != nil {
		return err
	}
	read, err := s.readServer(ctx, c, link, line)
	if err != nil {
		return s.linkError(ctx, link, err)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := claimCopy(tx, link.ID, link.ProjectID, link.Revision); err != nil {
			return err
		}
		current, err := linkByID(tx, link.ID)
		if err != nil {
			return err
		}
		*link = *current
		if _, err := applyLine(tx, link, read.after, read.versions); err != nil {
			return err
		}
		if err := clearLocalFiles(tx, link.ProjectID); err != nil {
			return err
		}
		if err := replaceTags(tx, link, read.tags); err != nil {
			return err
		}
		if err := replacePublications(tx, link.ID, read.pubs); err != nil {
			return err
		}
		return markRead(tx, link, s.now())
	})
}

// readServer reads the tags, the publication records and the line of the
// link's server project, every page of each. line is the copy of the line.
//
// The tags and the records are read before the line. The server's line
// only grows and the server puts a tag or a record only on a version of
// its line, so every version a tag or a record names is in the line read
// after them, also when someone pushes, tags or publishes during the
// read. A tag or a record on a version that is not in it, like a tag named
// "latest" or a malformed ID, is something a server that keeps the spec
// never answers, and fails the whole read with ErrUnsupportedServer: the
// copy is then not changed, rather than changed from an answer that cannot
// be trusted (checkRead).
func (s *Service) readServer(ctx context.Context, c *apiClient, link *ProjectLink, line []ServerVersion) (*serverRead, error) {
	read := &serverRead{}
	var err error
	if read.tags, err = s.readTags(ctx, c, link.ServerProjectID); err != nil {
		return nil, err
	}
	if read.pubs, err = s.readPublications(ctx, c, link.ServerProjectID); err != nil {
		return nil, err
	}
	if len(line) > 0 {
		last := line[len(line)-1].ID
		versions, err := s.readVersions(ctx, c, link.ServerProjectID, &last)
		switch {
		case err == nil:
			read.after, read.versions = &last, versions
		case !isUnknownAfter(err, last):
			return nil, err
		}
	}
	if read.after == nil {
		// The copy is empty, or the server's line does not continue it.
		versions, err := s.readVersions(ctx, c, link.ServerProjectID, nil)
		if err != nil {
			return nil, err
		}
		read.versions = versions
	}
	if err := checkRead(c, read, line); err != nil {
		return nil, err
	}
	return read, nil
}

// versionIDPattern and contentHashPattern are the spec's patterns of a
// version ID and of a content hash.
var (
	versionIDPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	contentHashPattern = regexp.MustCompile(`^sha-[0-9a-f]{12}$`)
)

// checkRead returns ErrUnsupportedServer when what readServer read breaks
// a rule of the spec: a version ID, base or content hash that does not
// have the spec's pattern; a tag name that artifact.CheckTagName refuses
// ("latest" among them), which the server refuses to write; a tag or a
// publication record on a version that is not in the line (the copy up
// to read.after and the versions read, or the versions read when the line
// was read whole); or a record with an empty host, repository, tag or
// digest. Such an answer is refused whole rather than in part: dropping a
// tag would read as the server having removed it, which a pull then
// removes here.
func checkRead(c *apiClient, read *serverRead, copied []ServerVersion) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s %s", ErrUnsupportedServer, c.host, fmt.Sprintf(format, args...))
	}
	inLine := make(map[string]bool, len(copied)+len(read.versions))
	if read.after != nil {
		for _, v := range copied {
			inLine[v.ID] = true
		}
	}
	for _, v := range read.versions {
		if !versionIDPattern.MatchString(v.ID) {
			return bad("listed a version whose ID is not 64 lowercase hex characters: %q", v.ID)
		}
		if v.BaseVersionID != nil && !versionIDPattern.MatchString(*v.BaseVersionID) {
			return bad("listed version %s with a base that is not a version ID: %q", local.ShortID(v.ID), *v.BaseVersionID)
		}
		if !contentHashPattern.MatchString(v.ContentHash) {
			return bad("listed version %s with a malformed content hash: %q", local.ShortID(v.ID), v.ContentHash)
		}
		inLine[v.ID] = true
	}
	for name, id := range read.tags {
		if err := artifact.CheckTagName(name); err != nil {
			return bad("listed a tag it cannot hold: %v", err)
		}
		if !inLine[id] {
			return bad("listed tag %q on version %s, which is not in its line", name, local.ShortID(id))
		}
	}
	for _, p := range read.pubs {
		if p.Host == "" || p.Repository == "" || p.Tag == "" || p.Digest == "" {
			return bad("listed a publication record with an empty host, repository, tag or digest")
		}
		if !inLine[p.VersionID] {
			return bad("listed the publication record of %s/%s:%s on version %s, which is not in its line", p.Host, p.Repository, p.Tag, local.ShortID(p.VersionID))
		}
	}
	return nil
}

// readVersions reads the server project's line after the version after,
// or whole when after is nil, every page of it. It checks only that the
// first version read is based on after; that the line is one chain, each
// version based on the one before it, is checked on the whole line when
// it is written to the copy (checkChain in writeLine), before anything is
// recorded here.
func (s *Service) readVersions(ctx context.Context, c *apiClient, serverProjectID string, after *string) ([]ServerVersion, error) {
	var out []ServerVersion
	seen := make(map[string]bool)
	err := s.pages(c, func(cursor *string) (int, string, error) {
		limit := pageLimit
		resp, err := c.api.ListVersionsWithResponse(ctx, serverProjectID, &serverapi.ListVersionsParams{After: after, Limit: &limit, Cursor: cursor})
		list, err := decoded(c, resp, err, func() *serverapi.VersionList { return resp.JSON200 })
		if err != nil {
			return 0, "", err
		}
		for _, v := range list.Versions {
			if seen[v.ID] {
				return 0, "", fmt.Errorf("%w: %s listed version %s twice", ErrUnsupportedServer, c.host, local.ShortID(v.ID))
			}
			seen[v.ID] = true
			out = append(out, serverVersionOf(v))
		}
		return len(list.Versions), list.NextCursor, nil
	})
	if err != nil {
		return nil, err
	}
	if after != nil && len(out) > 0 && !sameID(out[0].BaseVersionID, after) {
		return nil, fmt.Errorf("%w: %s listed version %s after %s, and it is not based on it",
			ErrUnsupportedServer, c.host, local.ShortID(out[0].ID), local.ShortID(*after))
	}
	return out, nil
}

// readTags reads the server project's tags, every page, by name.
func (s *Service) readTags(ctx context.Context, c *apiClient, serverProjectID string) (map[string]string, error) {
	out := make(map[string]string)
	err := s.pages(c, func(cursor *string) (int, string, error) {
		limit := pageLimit
		resp, err := c.api.ListTagsWithResponse(ctx, serverProjectID, &serverapi.ListTagsParams{Limit: &limit, Cursor: cursor})
		list, err := decoded(c, resp, err, func() *serverapi.TagList { return resp.JSON200 })
		if err != nil {
			return 0, "", err
		}
		for _, t := range list.Tags {
			if _, dup := out[t.Name]; dup {
				return 0, "", fmt.Errorf("%w: %s listed tag %q twice", ErrUnsupportedServer, c.host, t.Name)
			}
			out[t.Name] = t.VersionID
		}
		return len(list.Tags), list.NextCursor, nil
	})
	return out, err
}

// readPublications reads the server project's publication records, every
// page.
func (s *Service) readPublications(ctx context.Context, c *apiClient, serverProjectID string) ([]ServerPublication, error) {
	var out []ServerPublication
	seen := make(map[publicationKey]bool)
	err := s.pages(c, func(cursor *string) (int, string, error) {
		limit := pageLimit
		resp, err := c.api.ListPublicationsWithResponse(ctx, serverProjectID, &serverapi.ListPublicationsParams{Limit: &limit, Cursor: cursor})
		list, err := decoded(c, resp, err, func() *serverapi.PublicationList { return resp.JSON200 })
		if err != nil {
			return 0, "", err
		}
		for _, p := range list.Publications {
			key := publicationKey{p.Host, p.Repository, p.Tag}
			if seen[key] {
				return 0, "", fmt.Errorf("%w: %s listed the publication record of %s/%s:%s twice", ErrUnsupportedServer, c.host, p.Host, p.Repository, p.Tag)
			}
			seen[key] = true
			out = append(out, serverPublicationOf(p))
		}
		return len(list.Publications), list.NextCursor, nil
	})
	return out, err
}

// The bounds of one read of a list (a line, the tags or the publication
// records of one project, or the server project list). No real project or
// server comes near them: a line of 100,000 versions would also mean
// 100,000 pixi.lock files to fetch (assumption 46 of
// https://github.com/nebari-dev/nebi/issues/733), and at the spec's 500
// entries a page 10,000 pages hold 5,000,000 entries. A
// server that pages past them, or that sends a cursor it sent before in
// the same read, would page forever: that is ErrUnsupportedServer, and
// what was read so far is dropped.
const (
	// maxListPages is the most pages one read of a list requests.
	maxListPages = 10_000
	// maxListEntries is the most entries one read of a list holds.
	maxListEntries = 100_000
)

// pages calls read for each page of a list, starting with no cursor and
// then with each next cursor read returns, until one is empty. read
// returns the number of entries of its page. A cursor that was already
// sent in this read, more than maxListPages pages or more than
// maxListEntries entries are ErrUnsupportedServer (s.listBounds, which
// tests lower).
func (s *Service) pages(c *apiClient, read func(cursor *string) (entries int, next string, err error)) error {
	maxPages, maxEntries := s.listBounds.pages, s.listBounds.entries
	var cursor *string
	seen := make(map[[sha256.Size]byte]bool)
	total := 0
	for page := 1; ; page++ {
		n, next, err := read(cursor)
		if err != nil {
			return err
		}
		total += n
		if total > maxEntries {
			return fmt.Errorf("%w: %s listed more than %d entries", ErrUnsupportedServer, c.host, maxEntries)
		}
		if next == "" {
			return nil
		}
		if page == maxPages {
			return fmt.Errorf("%w: %s listed more than %d pages", ErrUnsupportedServer, c.host, maxPages)
		}
		key := sha256.Sum256([]byte(next))
		if seen[key] {
			return fmt.Errorf("%w: %s returned a page cursor it had returned before", ErrUnsupportedServer, c.host)
		}
		seen[key] = true
		cursor = &next
	}
}

// isUnknownAfter reports whether err is the server's answer that after,
// the `after` of a version list, is not in the project's line: a 404
// not_found in the server's error shape whose details are
// VersionNotFoundDetails naming after. The copy is then not a prefix of
// the server's line. A 404 with no version_id is the project that does
// not exist, and a 422 is an after the server cannot parse; neither is
// this answer. The 422 invalid_parameter that servers before the change
// of the contract gave for an unknown after is not taken for it.
func isUnknownAfter(err error, after string) bool {
	var se *ServerError
	if !errors.As(err, &se) || !se.fromBody || se.Status != http.StatusNotFound || se.Code != string(serverapi.ErrorCodeNotFound) {
		return false
	}
	id, _ := se.Details["version_id"].(string)
	return id == after
}

// fetchFiles fetches and stores the files of each version of the copy of
// the link's line that is not on this machine and has none yet, the first
// first, one request and one transaction each.
func (s *Service) fetchFiles(ctx context.Context, c *apiClient, link *ProjectLink) error {
	db := s.db.WithContext(ctx)
	line, err := copyLine(db, link.ID)
	if err != nil {
		return err
	}
	var withFiles, here []string
	if err := db.Model(&ServerVersion{}).Where("link_id = ? AND manifest <> ''", link.ID).Pluck("id", &withFiles).Error; err != nil {
		return fmt.Errorf("reading the copy of the server's line: %w", err)
	}
	if err := db.Model(&local.ProjectVersion{}).Where("project_id = ?", link.ProjectID).Pluck("id", &here).Error; err != nil {
		return fmt.Errorf("reading the project's versions: %w", err)
	}
	skip := make(map[string]bool, len(withFiles)+len(here))
	for _, id := range append(withFiles, here...) {
		skip[id] = true
	}
	for _, sv := range line {
		if skip[sv.ID] {
			continue
		}
		resp, err := c.api.GetVersionWithResponse(ctx, link.ServerProjectID, sv.ID)
		got, err := decoded(c, resp, err, func() *serverapi.VersionWithFiles { return resp.JSON200 })
		if err != nil {
			return err
		}
		if err := checkFiles(sv, got); err != nil {
			return err
		}
		err = db.Transaction(func(tx *gorm.DB) error {
			return storeFiles(tx, link.ID, sv.ID, got.Manifest, got.Lock)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// checkFiles checks the files the server returned for sv, a version of the
// copy, against its ID and content hash.
func checkFiles(sv ServerVersion, got *serverapi.VersionWithFiles) error {
	if got.ID != sv.ID {
		return rejected(sv.ID, RejectedIDMismatch, "", "", "the server answered version %s for %s", local.ShortID(got.ID), local.ShortID(sv.ID))
	}
	if strings.TrimSpace(got.Manifest) == "" || strings.TrimSpace(got.Lock) == "" {
		return rejected(sv.ID, RejectedInvalidFiles, "", "", "server version %s has no pixi.toml or no pixi.lock", local.ShortID(sv.ID))
	}
	want := artifact.VersionID(artifact.VersionInputs{
		Base:      sv.BaseVersionID,
		Manifest:  got.Manifest,
		Lock:      got.Lock,
		Author:    sv.Author,
		CreatedAt: sv.CreatedAt,
	})
	if want != sv.ID {
		return rejected(sv.ID, RejectedIDMismatch, "", "", "server version %s: its base, files, author and creation time hash to %s", local.ShortID(sv.ID), local.ShortID(want))
	}
	if hash := contenthash.Hash(got.Manifest, got.Lock); hash != sv.ContentHash {
		return rejected(sv.ID, RejectedIDMismatch, "", "", "server version %s: its files hash to %s, not %s", local.ShortID(sv.ID), hash, sv.ContentHash)
	}
	return nil
}

// linkError maps the error of a read of the link's server project (a list
// or a version's files), which needs Can view: the server's answer that
// the project does not exist, or that the user cannot view it, is
// ErrServerProjectGone or ErrForbidden, and the link is marked gone or
// denied. Only an answer in the server's error shape with that code counts:
// a 404 or a 403 from a proxy in front of the server says nothing about the
// project. A 404 that names a version (VersionNotFoundDetails) is about the
// version, not the project, and is returned as it is, as is every other
// error.
//
// Pass it only the errors of reads. The errors of writes go to writeError.
func (s *Service) linkError(ctx context.Context, link *ProjectLink, err error) error {
	return s.projectError(ctx, link, err, false)
}

// writeError maps the error of a write to the link's server project (a
// push of a version, a tag set or removed, a publication record set or
// removed), which needs Can edit. It is linkError's mapping with one
// difference: a 403 says that the user cannot edit the project, and they
// may still view it. That is ErrForbidden, and the link is not marked
// denied; a read decides that (a push refreshes first, and a viewer's
// refresh succeeds). The server's 404 for a project that does not exist
// marks the link gone, as for a read: the project is gone whatever the
// user's role.
func (s *Service) writeError(ctx context.Context, link *ProjectLink, err error) error {
	return s.projectError(ctx, link, err, true)
}

// projectError is linkError, and writeError when write is set.
func (s *Service) projectError(ctx context.Context, link *ProjectLink, err error, write bool) error {
	var se *ServerError
	if err == nil || !errors.As(err, &se) || !se.fromBody {
		return err
	}
	var status string
	switch {
	case se.Status == http.StatusNotFound && se.Code == string(serverapi.ErrorCodeNotFound) && se.Details["version_id"] == nil:
		status, err = linkGone, fmt.Errorf("%w: %s", ErrServerProjectGone, se.Host)
	case se.Status == http.StatusForbidden && se.Code == string(serverapi.ErrorCodeForbidden) && write:
		return fmt.Errorf("%w: %s: the user cannot edit the project", ErrForbidden, se.Host)
	case se.Status == http.StatusForbidden && se.Code == string(serverapi.ErrorCodeForbidden):
		status, err = linkDenied, fmt.Errorf("%w: %s", ErrForbidden, se.Host)
	default:
		return err
	}
	// Bookkeeping, as the connection's state is: it is written when the
	// caller's context has ended.
	if merr := markLink(s.db.WithContext(context.WithoutCancel(ctx)), link.ID, status, s.now()); merr != nil {
		return errors.Join(err, merr)
	}
	return err
}

// canonicalID is id in its canonical form, or "" when it is not a UUID:
// a user ID that matches no one.
func canonicalID(id string) string {
	u, err := uuid.Parse(id)
	if err != nil {
		return ""
	}
	return u.String()
}

// serverVersionOf is the copy's row for a version the server returned,
// without its link and files.
func serverVersionOf(v serverapi.Version) ServerVersion {
	return ServerVersion{
		ID:            v.ID,
		BaseVersionID: v.BaseVersionID,
		ContentHash:   v.ContentHash,
		Author:        v.Author,
		Description:   v.Description,
		CreatedAt:     v.CreatedAt.UTC().Truncate(time.Microsecond),
		PushedBy:      v.PushedBy.Username,
		PushedByID:    canonicalID(v.PushedBy.ID),
		PushedAt:      v.PushedAt.UTC(),
	}
}

// serverPublicationOf is the copy's row for a record the server returned,
// without its link.
func serverPublicationOf(p serverapi.Publication) ServerPublication {
	return ServerPublication{
		Host:       p.Host,
		Repository: p.Repository,
		Tag:        p.Tag,
		VersionID:  p.VersionID,
		Digest:     p.Digest,
		ReportedBy: p.ReportedBy.Username,
		ReportedAt: p.ReportedAt.UTC(),
	}
}
