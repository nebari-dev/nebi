package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// SyncState is where one version is, relative to the server's line.
type SyncState string

const (
	SyncOnServer    SyncState = "on_server"     // in the server's line and on this machine
	SyncReadyToPush SyncState = "ready_to_push" // not on the server, builds on its latest
	SyncNeedsRebase SyncState = "needs_rebase"  // not on the server, does not build on its latest
	SyncServerOnly  SyncState = "server_only"   // in the server's line, not on this machine
)

// ProjectState is where a project is, relative to the server's line.
type ProjectState string

const (
	StateNotLinked ProjectState = "not_linked" // no link on the connected server
	StateInSync    ProjectState = "in_sync"
	StateAhead     ProjectState = "ahead"    // unpushed versions, all ready to push
	StateBehind    ProjectState = "behind"   // server-only versions, nothing unpushed
	StateDiverged  ProjectState = "diverged" // an unpushed version needs a rebase
	StateGone      ProjectState = "gone"     // deleted on the server
	StateDenied    ProjectState = "denied"   // no longer shared with the user
)

// VersionSync is one row of a linked project's version list.
type VersionSync struct {
	// Version is nil for a version that is only on the server.
	Version *local.ProjectVersionSummary `json:"version,omitempty"`
	// Server is nil for a version that is not on the server. It holds no
	// files.
	Server *ServerVersion `json:"server,omitempty"`
	// State is empty when the project is not linked: its versions have no
	// sync state.
	State          SyncState `json:"sync_state"`
	NewestOnServer bool      `json:"newest_on_server"`
	// ServerTags are the server's tags on the version, as last read, by
	// name. Never nil.
	ServerTags []string `json:"server_tags"`
	// ServerPublications are the publication records the server has for
	// the version. Never nil.
	ServerPublications []ServerPublication `json:"server_publications"`
}

// id is the version's ID.
func (v VersionSync) id() string {
	if v.Version != nil {
		return v.Version.ID
	}
	return v.Server.ID
}

// TagState is where one tag name is, relative to the server.
type TagState string

const (
	TagInSync          TagState = "in_sync"           // on the same version here and on the server
	TagChangedHere     TagState = "changed_here"      // set, moved or removed here since the two agreed
	TagChangedOnServer TagState = "changed_on_server" // set, moved or removed on the server since then
	TagConflict        TagState = "conflict"          // changed on both sides, and they differ
)

// TagSync is one tag name of a linked project. A version ID is empty when
// that side has no tag of the name.
type TagSync struct {
	Name            string   `json:"name"`
	State           TagState `json:"state"`
	VersionID       string   `json:"version_id"`        // here
	ServerVersionID string   `json:"server_version_id"` // on the server, as last read
}

// TagSeen is a tag as a caller showed it to the user before asking about
// it: the version it was on here and the one the server had it on (""
// for none). A push or a pull that carries a list of them overwrites or
// resets those tags only while they are still where they were seen.
type TagSeen struct {
	Name            string `json:"name"`
	VersionID       string `json:"version_id"`
	ServerVersionID string `json:"server_version_id"`
}

// tagChoice returns whether a push overwrites, or a pull resets, a tag
// change: every one when all is set, otherwise a tag in seen that is
// still where it was seen.
func tagChoice(all bool, seen []TagSeen) func(TagSync) bool {
	return func(t TagSync) bool {
		return all || slices.Contains(seen, TagSeen{Name: t.Name, VersionID: t.VersionID, ServerVersionID: t.ServerVersionID})
	}
}

// MissingVersion is a server version this machine does not have.
type MissingVersion struct {
	ServerVersion
	// Added, Removed and Changed are the requested packages that differ
	// from the version's base (artifact.DiffRequirements). All three are
	// empty while a refresh has not fetched the files of the version or of
	// its base. Never nil.
	Added   []string `json:"added"`
	Removed []string `json:"removed"`
	Changed []string `json:"changed"`
}

// ProjectSync is where a project is relative to the connected server, as of
// the last refresh (Link.SyncedAt).
type ProjectSync struct {
	// Link is the project's link to the connected server. Nil when the
	// project is not linked to it.
	Link     *ProjectLink     `json:"link,omitempty"`
	State    ProjectState     `json:"state"`
	Unpushed int              `json:"unpushed"`
	Missing  []MissingVersion `json:"missing"`
	// Tags lists the tags that are not in sync. TagsDiverged is true when
	// one of them was changed here.
	Tags         []TagSync `json:"tags"`
	TagsDiverged bool      `json:"tags_diverged"`
	// PublicationsToSend counts the publication records a push would set
	// on the server. It includes a record the server has as it is
	// published here, reported by the signed-in user, that this machine
	// has not recorded as sent: a push that stopped after the server stored
	// it. The push sets it again, which changes nothing on the server, so
	// that an unpublish here can remove it later.
	PublicationsToSend int `json:"publications_to_send"`
	// PublicationsToRemove counts the publication records a push would
	// remove from the server: those this machine sent of publications
	// that were unpublished or forgotten here since.
	PublicationsToRemove int `json:"publications_to_remove"`
}

// errNoLocal: the service was built without Options.Local.
var errNoLocal = errors.New("server: Options.Local is required to read a project's sync state")

// GetSync returns where the project is relative to the connected server,
// computed from this machine's versions and its copy of the server's line.
// It never contacts the server: the state is as old as the last refresh.
//
// A project with no link on the connected server, or with no connection,
// is StateNotLinked. A link the last refresh found gone or denied makes it
// StateGone or StateDenied; the rest is still computed from the copy of
// the last refresh that succeeded. It returns local.ErrNotFound for an
// unknown project.
func (s *Service) GetSync(ctx context.Context, projectID uuid.UUID) (*ProjectSync, error) {
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.projectSync(ctx, v)
}

// ListVersions returns the project's versions with their sync state: the
// versions on this machine, and, on a linked project, the versions only on
// the server. It never contacts the server.
//
// The list is in chain order, newest first: the unpushed versions, then
// the versions only on the server (on a project that is behind they come
// before this machine's latest; on a diverged one after the unpushed
// versions), then the versions both sides have. Every row carries its
// base, so a caller can show where the two chains part. A project that is
// not linked lists its versions as sdk/local does, with no sync state.
func (s *Service) ListVersions(ctx context.Context, projectID uuid.UUID) ([]VersionSync, error) {
	v, err := s.loadView(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return v.rows(), nil
}

// syncView is a project as this machine knows it: its versions, and the
// copy of the line of its link to the connected server. Push, pull and
// rebase compute what to do from it.
type syncView struct {
	projectID uuid.UUID
	// versions is the project's chain, newest first.
	versions []local.ProjectVersionSummary
	// link is the project's link to the connected server; nil when it has
	// none, or when there is no connection. The fields below are empty
	// then.
	link *ProjectLink
	// line is the copy of the server's line, the first version first,
	// without files.
	line []ServerVersion
	tags []ServerTag
	pubs []ServerPublication
	// user is the username the connection is signed in as; noAuth is true
	// on a server with authentication disabled, where every request runs
	// as one user. They say which publication records the server has from
	// this machine's user (reportedByUser).
	user   string
	noAuth bool

	here     map[string]int // version ID -> index in versions
	onServer map[string]int // version ID -> index in line
	state    map[string]SyncState
}

// loadView reads the project's versions through sdk/local and the copy of
// the line of its link to the connected server. It makes no network call.
func (s *Service) loadView(ctx context.Context, projectID uuid.UUID) (*syncView, error) {
	if s.local == nil {
		return nil, errNoLocal
	}
	versions, err := s.local.ListVersions(ctx, projectID)
	if err != nil {
		return nil, err
	}
	v := &syncView{projectID: projectID, versions: versions}
	db := s.db.WithContext(ctx)
	conn, err := readConnection(db)
	if err != nil && !errors.Is(err, ErrNotConnected) {
		return nil, err
	}
	if conn != nil {
		v.user, v.noAuth = conn.Username, conn.Auth == AuthNone
		err = db.Transaction(func(tx *gorm.DB) error {
			link, err := linkOn(tx, projectID, conn.URL)
			if err != nil || link == nil {
				return err
			}
			v.link = link
			if v.line, err = copyLine(tx, link.ID); err != nil {
				return err
			}
			if err := tx.Where("link_id = ?", link.ID).Order("name").Find(&v.tags).Error; err != nil {
				return fmt.Errorf("reading the server's tags: %w", err)
			}
			if err := tx.Where("link_id = ?", link.ID).Order("host, repository, tag").Find(&v.pubs).Error; err != nil {
				return fmt.Errorf("reading the server's publication records: %w", err)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	v.index()
	return v, nil
}

// index computes the maps of the view and the sync state of each version
// on this machine.
func (v *syncView) index() {
	v.here = make(map[string]int, len(v.versions))
	for i, pv := range v.versions {
		v.here[pv.ID] = i
	}
	v.onServer = make(map[string]int, len(v.line))
	for i, sv := range v.line {
		v.onServer[sv.ID] = i
	}
	v.state = make(map[string]SyncState, len(v.versions)+len(v.line))
	if v.link == nil {
		return
	}
	latest := v.serverLatest()
	for _, pv := range v.versions {
		if _, ok := v.onServer[pv.ID]; ok {
			v.state[pv.ID] = SyncOnServer
			continue
		}
		// Follow the base through the other unpushed versions to the first
		// version that is on the server, or to the start of the chain.
		base := pv.BaseVersionID
		for base != nil {
			if _, ok := v.onServer[*base]; ok {
				break
			}
			i, ok := v.here[*base]
			if !ok {
				break
			}
			base = v.versions[i].BaseVersionID
		}
		if sameID(base, latest) {
			v.state[pv.ID] = SyncReadyToPush
		} else {
			v.state[pv.ID] = SyncNeedsRebase
		}
	}
	for _, sv := range v.line {
		if _, ok := v.here[sv.ID]; !ok {
			v.state[sv.ID] = SyncServerOnly
		}
	}
}

// serverLatest is the last version of the copy of the server's line, nil
// when the copy is empty.
func (v *syncView) serverLatest() *string {
	if len(v.line) == 0 {
		return nil
	}
	return &v.line[len(v.line)-1].ID
}

// unpushed returns the versions on this machine that are not on the
// server, oldest first: the chain a push sends, or a rebase moves.
func (v *syncView) unpushed() []local.ProjectVersionSummary {
	if v.link == nil {
		return nil
	}
	var out []local.ProjectVersionSummary
	for i := len(v.versions) - 1; i >= 0; i-- {
		if _, ok := v.onServer[v.versions[i].ID]; !ok {
			out = append(out, v.versions[i])
		}
	}
	return out
}

// serverOnly returns the versions of the server's line that are not on
// this machine, the first first.
func (v *syncView) serverOnly() []ServerVersion {
	var out []ServerVersion
	for _, sv := range v.line {
		if _, ok := v.here[sv.ID]; !ok {
			out = append(out, sv)
		}
	}
	return out
}

// projectState is the project's state (see ProjectState).
func (v *syncView) projectState() ProjectState {
	switch {
	case v.link == nil:
		return StateNotLinked
	case v.link.Status == linkGone:
		return StateGone
	case v.link.Status == linkDenied:
		return StateDenied
	}
	unpushed := 0
	for _, pv := range v.versions {
		switch v.state[pv.ID] {
		case SyncNeedsRebase:
			return StateDiverged
		case SyncReadyToPush:
			unpushed++
		}
	}
	switch {
	case unpushed > 0:
		return StateAhead
	case len(v.serverOnly()) > 0:
		return StateBehind
	}
	return StateInSync
}

// tagStates returns the state of every tag name either side has or the
// two last agreed on, by name. "latest" is never among them.
func (v *syncView) tagStates() []TagSync {
	if v.link == nil {
		return nil
	}
	here := make(map[string]string)
	for _, pv := range v.versions {
		for _, name := range pv.Tags {
			if name != local.LatestTag {
				here[name] = pv.ID
			}
		}
	}
	rows := make(map[string]ServerTag, len(v.tags))
	for _, t := range v.tags {
		rows[t.Name] = t
	}
	names := make([]string, 0, len(here)+len(rows))
	for name := range here {
		names = append(names, name)
	}
	for name := range rows {
		if _, ok := here[name]; !ok {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	out := make([]TagSync, 0, len(names))
	for _, name := range names {
		var mine *string
		if id, ok := here[name]; ok {
			mine = &id
		}
		row := rows[name]
		out = append(out, TagSync{
			Name:            name,
			State:           tagState(mine, row.VersionID, row.SyncedVersionID),
			VersionID:       deref(mine),
			ServerVersionID: deref(row.VersionID),
		})
	}
	return out
}

// tagState is the state of a tag that is on here on this machine, on
// server on the server, and was on synced when both last agreed. Nil is no
// version.
func tagState(here, server, synced *string) TagState {
	switch {
	case sameID(here, server):
		return TagInSync
	case sameID(server, synced):
		return TagChangedHere
	case sameID(here, synced):
		return TagChangedOnServer
	}
	return TagConflict
}

// publicationChanges returns what a push would send of the publication
// records (https://github.com/nebari-dev/nebi/issues/733, "Publication
// records"): the references published here whose version is on the server
// or ready to push, which the copy lacks or has on another version or
// digest; and the records this machine sent that are no longer published
// here.
//
// A reference the copy has on the same version and digest is set too when
// the copy's record is not marked as sent here and the server has it from
// this machine's user (reportedByUser): this machine sent it, and the push
// stopped before it recorded the answer (the answer was lost, or the
// process ended), or a first push was answered 200, which writes no
// record. Setting it changes nothing on the server, and records it as sent
// here, so an unpublish here removes it with the next push (assumption 48
// of https://github.com/nebari-dev/nebi/issues/733). A record of the same
// reference, version and digest that another user reported is not taken as
// sent here; on a server with authentication disabled every client is the
// same user, so none can be told apart.
func (v *syncView) publicationChanges(refs []PublishedRef) (set []PublishedRef, remove []ServerPublication) {
	if v.link == nil {
		return nil, nil
	}
	copied := make(map[publicationKey]ServerPublication, len(v.pubs))
	for _, p := range v.pubs {
		copied[keyOf(p)] = p
	}
	published := make(map[publicationKey]bool, len(refs))
	for _, r := range refs {
		key := publicationKey{r.Host, r.Repository, r.Tag}
		published[key] = true
		if st := v.state[r.VersionID]; st != SyncOnServer && st != SyncReadyToPush {
			continue
		}
		if p, ok := copied[key]; ok && p.VersionID == r.VersionID && p.Digest == r.Digest && (p.SentHere || !v.reportedByUser(p)) {
			continue
		}
		set = append(set, r)
	}
	for _, p := range v.pubs {
		if p.SentHere && !published[keyOf(p)] {
			remove = append(remove, p)
		}
	}
	return set, remove
}

// reportedByUser reports whether the server has the record p from the
// user this machine is signed in as. On a server with authentication
// disabled every request runs as one user, so every record is.
func (v *syncView) reportedByUser(p ServerPublication) bool {
	return v.noAuth || (v.user != "" && p.ReportedBy == v.user)
}

// rows is ListVersions' list (see ListVersions).
func (v *syncView) rows() []VersionSync {
	out := make([]VersionSync, 0, len(v.versions)+len(v.line))
	add := func(pv *local.ProjectVersionSummary, sv *ServerVersion) {
		row := VersionSync{Version: pv, Server: sv, ServerTags: []string{}, ServerPublications: []ServerPublication{}}
		id := row.id()
		row.State = v.state[id]
		if latest := v.serverLatest(); latest != nil && *latest == id {
			row.NewestOnServer = true
		}
		for _, t := range v.tags {
			if t.VersionID != nil && *t.VersionID == id {
				row.ServerTags = append(row.ServerTags, t.Name)
			}
		}
		for _, p := range v.pubs {
			if p.VersionID == id {
				row.ServerPublications = append(row.ServerPublications, p)
			}
		}
		out = append(out, row)
	}
	server := func(id string) *ServerVersion {
		if i, ok := v.onServer[id]; ok {
			sv := v.line[i]
			return &sv
		}
		return nil
	}
	// Unpushed, then the server's versions that are not here, then the
	// versions both sides have, each newest first.
	for i := range v.versions {
		if _, ok := v.onServer[v.versions[i].ID]; !ok {
			add(&v.versions[i], nil)
		}
	}
	for i := len(v.line) - 1; i >= 0; i-- {
		if _, ok := v.here[v.line[i].ID]; !ok {
			add(nil, server(v.line[i].ID))
		}
	}
	for i := range v.versions {
		if _, ok := v.onServer[v.versions[i].ID]; ok {
			add(&v.versions[i], server(v.versions[i].ID))
		}
	}
	return out
}

// projectSync is GetSync's result for the view.
func (s *Service) projectSync(ctx context.Context, v *syncView) (*ProjectSync, error) {
	out := &ProjectSync{
		Link:    v.link,
		State:   v.projectState(),
		Missing: []MissingVersion{},
		Tags:    []TagSync{},
	}
	if v.link == nil {
		return out, nil
	}
	for _, pv := range v.versions {
		if st := v.state[pv.ID]; st == SyncReadyToPush || st == SyncNeedsRebase {
			out.Unpushed++
		}
	}
	missing, err := s.missing(ctx, v)
	if err != nil {
		return nil, err
	}
	out.Missing = missing
	for _, t := range v.tagStates() {
		if t.State == TagInSync {
			continue
		}
		out.Tags = append(out.Tags, t)
		if t.State == TagChangedHere || t.State == TagConflict {
			out.TagsDiverged = true
		}
	}
	refs, err := s.publishedRefs(ctx, v.projectID)
	if err != nil {
		return nil, err
	}
	set, remove := v.publicationChanges(refs)
	out.PublicationsToSend, out.PublicationsToRemove = len(set), len(remove)
	return out, nil
}

// publishedRefs returns Options.Publications for the project, or nothing
// when it is not set.
func (s *Service) publishedRefs(ctx context.Context, projectID uuid.UUID) ([]PublishedRef, error) {
	if s.publications == nil {
		return nil, nil
	}
	refs, err := s.publications(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("reading the project's publications: %w", err)
	}
	return refs, nil
}

// missing returns the server's versions that are not on this machine, the
// first first, each with the requested packages that differ from its base.
// The diff is computed here from pixi.toml files on this machine: the
// version's own from the copy, where a refresh stored it, and its base's
// from the copy or, for a base that is on this machine, from the version
// row. It makes no network call.
func (s *Service) missing(ctx context.Context, v *syncView) ([]MissingVersion, error) {
	only := v.serverOnly()
	out := make([]MissingVersion, 0, len(only))
	if len(only) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(only)+1)
	for _, sv := range only {
		ids = append(ids, sv.ID)
	}
	var files []ServerVersion
	if err := s.db.WithContext(ctx).Select("id", "manifest").Where("link_id = ? AND id IN ?", v.link.ID, ids).
		Find(&files).Error; err != nil {
		return nil, fmt.Errorf("reading the pixi.toml files of the server's versions: %w", err)
	}
	manifests := make(map[string]string, len(files))
	for _, f := range files {
		manifests[f.ID] = f.Manifest
	}
	for _, sv := range only {
		mv := MissingVersion{ServerVersion: sv, Added: []string{}, Removed: []string{}, Changed: []string{}}
		next := manifests[sv.ID]
		base, known := "", true
		if sv.BaseVersionID != nil {
			if _, here := v.here[*sv.BaseVersionID]; here {
				m, err := s.local.GetVersionFile(ctx, v.projectID, *sv.BaseVersionID, local.FileManifest)
				if err != nil {
					return nil, err
				}
				base = m
			} else {
				base = manifests[*sv.BaseVersionID]
			}
			known = base != ""
		}
		if next != "" && known {
			// The server checked that each pixi.toml parses, so an error
			// here only leaves the lists empty.
			if diff, err := artifact.DiffRequirements(base, next); err == nil {
				mv.Added, mv.Removed, mv.Changed = diff.Added, diff.Removed, diff.Changed
			}
		}
		out = append(out, mv)
	}
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
