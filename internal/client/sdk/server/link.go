package server

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// ProjectLink ties a local project to a project on a server
// (https://github.com/nebari-dev/nebi/issues/733, "Client data model").
// A local project has at most one link per server URL, and several local
// projects can be linked to one server project, each with its own copy of
// the server's line (https://github.com/nebari-dev/nebi/issues/734).
//
// A link is active while its ServerURL is the connected server's URL.
// Disconnecting, or connecting to another server, keeps it: the project
// then reads as not linked, and connecting to the same URL again makes the
// link active again.
type ProjectLink struct {
	ID        uuid.UUID `gorm:"type:text;primaryKey" json:"id"`
	ProjectID uuid.UUID `gorm:"type:text;not null;uniqueIndex:idx_client_project_links,priority:1" json:"project_id"`
	// ServerURL is the normalized URL of the connection the link was made
	// on.
	ServerURL       string `gorm:"not null;uniqueIndex:idx_client_project_links,priority:2" json:"server_url"`
	ServerProjectID string `gorm:"not null" json:"server_project_id"`
	// LatestVersionID is the server's latest version as of SyncedAt: the
	// last version of the copy of the line.
	LatestVersionID *string `gorm:"type:text" json:"latest_version_id,omitempty"`
	// SyncedAt is the last time the server's line was read with success.
	SyncedAt *time.Time `json:"synced_at,omitempty"`
	// ServerProjectName is the server project's name, as last read. It is
	// written when the link is made, and by a refresh of the server project
	// list.
	ServerProjectName string `json:"server_project_name"`
	// Status is what the last refresh found: "ok", "gone" (the server
	// answered not_found) or "denied" (it answered forbidden). StatusAt is
	// when it was set to its current value.
	Status   string     `gorm:"not null;default:ok" json:"status"`
	StatusAt *time.Time `json:"status_at,omitempty"`
}

// TableName keeps the client table apart from the server's tables.
func (ProjectLink) TableName() string { return "client_project_links" }

// ServerVersion is one version of a server project's line, as last read.
// The copy of a link's line is a chain: the first version has no base, and
// each other one is based on the one before it.
type ServerVersion struct {
	LinkID        uuid.UUID `gorm:"type:text;primaryKey" json:"-"`
	ID            string    `gorm:"type:text;primaryKey" json:"id"`
	BaseVersionID *string   `gorm:"type:text" json:"base_version_id,omitempty"`
	ContentHash   string    `gorm:"type:text;not null" json:"content_hash"`
	Author        string    `json:"author"`
	Description   string    `gorm:"type:text" json:"description,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	// PushedBy is the username of the user who pushed it.
	PushedBy string    `json:"pushed_by"`
	PushedAt time.Time `json:"pushed_at"`
	// Manifest and Lock are the version's pixi.toml and pixi.lock. They are
	// kept only while the version is not on this machine: a refresh fetches
	// them, and a pull records them in the version row and empties them
	// here. Both are set or both are empty.
	Manifest string `gorm:"type:text" json:"-"`
	Lock     string `gorm:"type:text" json:"-"`
}

// TableName keeps the client table apart from the server's tables.
func (ServerVersion) TableName() string { return "client_server_versions" }

// ServerTag is what this machine knows about one tag name of a linked
// project. A row with neither version is not kept.
type ServerTag struct {
	LinkID uuid.UUID `gorm:"type:text;primaryKey" json:"-"`
	Name   string    `gorm:"primaryKey" json:"name"`
	// VersionID is the version the tag is on on the server, as last read.
	// Nil when the server has no tag of that name.
	VersionID *string `gorm:"type:text" json:"version_id,omitempty"`
	// SyncedVersionID is where the tag was when this machine and the
	// server last agreed on it. Nil when neither had it then. It never
	// names a version that is not on the server.
	SyncedVersionID *string `gorm:"type:text" json:"synced_version_id,omitempty"`
}

// TableName keeps the client table apart from the server's tables.
func (ServerTag) TableName() string { return "client_server_tags" }

// ServerPublication is one publication record of a linked project, as last
// read from the server.
type ServerPublication struct {
	LinkID     uuid.UUID `gorm:"type:text;primaryKey" json:"-"`
	Host       string    `gorm:"primaryKey" json:"host"`
	Repository string    `gorm:"primaryKey" json:"repository"`
	Tag        string    `gorm:"primaryKey" json:"tag"`
	VersionID  string    `gorm:"type:text;not null;index" json:"version_id"`
	Digest     string    `json:"digest"`
	// ReportedBy is the username of the user who sent the record.
	ReportedBy string    `json:"reported_by"`
	ReportedAt time.Time `json:"reported_at"`
	// SentHere is true when this machine sent the record. This machine
	// removes no other record from the server.
	SentHere bool `gorm:"not null" json:"-"`
}

// TableName keeps the client table apart from the server's tables.
func (ServerPublication) TableName() string { return "client_server_publications" }

// The values of ProjectLink.Status.
const (
	linkOK     = "ok"
	linkGone   = "gone"
	linkDenied = "denied"
)

// serverVersionColumns are the columns of a ServerVersion without its
// files, which can be several MB.
var serverVersionColumns = []string{"link_id", "id", "base_version_id", "content_hash", "author", "description", "created_at", "pushed_by", "pushed_at"}

// errLinkExists: createLink was asked for a second link of a project to
// one server URL.
var errLinkExists = errors.New("the project is already linked to a project on that server")

// errCopyChanged: the copy of a line changed between the read of the
// server and the transaction that updates it, so the versions read do not
// continue it. Refreshing again reads from the new copy.
var errCopyChanged = errors.New("the copy of the server's line changed during the update")

// newLink is what createLink records.
type newLink struct {
	ProjectID uuid.UUID
	// ServerURL is the connection's normalized URL (Connection.URL).
	ServerURL         string
	ServerProjectID   string
	ServerProjectName string
}

// createLink records a link of a local project to a server project, with
// an empty copy of the line, in tx. A first push and an import call it in
// the transaction that records what they read from the server, and then
// fill the copy with applyLine, replaceTags and replacePublications.
//
// It returns local.ErrNotFound when the project does not exist, and
// errLinkExists when the project already has a link to that URL: a
// project has at most one link per server (assumption 17 of
// https://github.com/nebari-dev/nebi/issues/733). An import makes a new
// local project each time, so a second import of one server project is
// another project with its own link, never a second link.
func createLink(tx *gorm.DB, nl newLink, now time.Time) (*ProjectLink, error) {
	var projects int64
	if err := tx.Model(&local.Project{}).Where("id = ?", nl.ProjectID).Count(&projects).Error; err != nil {
		return nil, fmt.Errorf("checking project %s: %w", nl.ProjectID, err)
	}
	if projects == 0 {
		return nil, fmt.Errorf("%w: project %s", local.ErrNotFound, nl.ProjectID)
	}
	existing, err := linkOn(tx, nl.ProjectID, nl.ServerURL)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, fmt.Errorf("%w: %s", errLinkExists, nl.ServerURL)
	}
	at := now.UTC()
	l := &ProjectLink{
		ID:                uuid.New(),
		ProjectID:         nl.ProjectID,
		ServerURL:         nl.ServerURL,
		ServerProjectID:   nl.ServerProjectID,
		ServerProjectName: nl.ServerProjectName,
		Status:            linkOK,
		StatusAt:          &at,
	}
	if err := tx.Create(l).Error; err != nil {
		return nil, fmt.Errorf("recording the link to %s: %w", nl.ServerURL, err)
	}
	return l, nil
}

// linkOn returns the project's link to serverURL, or nil when it has none.
func linkOn(tx *gorm.DB, projectID uuid.UUID, serverURL string) (*ProjectLink, error) {
	var links []ProjectLink
	if err := tx.Where("project_id = ? AND server_url = ?", projectID, serverURL).Limit(1).Find(&links).Error; err != nil {
		return nil, fmt.Errorf("reading the links of project %s: %w", projectID, err)
	}
	if len(links) == 0 {
		return nil, nil
	}
	return &links[0], nil
}

// linkByID returns a link, or nil when no link has that ID.
func linkByID(tx *gorm.DB, id uuid.UUID) (*ProjectLink, error) {
	var links []ProjectLink
	if err := tx.Where("id = ?", id).Limit(1).Find(&links).Error; err != nil {
		return nil, fmt.Errorf("reading link %s: %w", id, err)
	}
	if len(links) == 0 {
		return nil, nil
	}
	return &links[0], nil
}

// copyLine returns the copy of a link's line, the first version first,
// without files. The order follows the bases: the latest version is the
// one no other version is based on.
func copyLine(tx *gorm.DB, linkID uuid.UUID) ([]ServerVersion, error) {
	var rows []ServerVersion
	if err := tx.Select(serverVersionColumns).Where("link_id = ?", linkID).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading the copy of the server's line: %w", err)
	}
	return orderLine(rows)
}

// orderLine puts the versions of one line in the order of their bases,
// the first version first. It fails when they are not one chain.
func orderLine(rows []ServerVersion) ([]ServerVersion, error) {
	if len(rows) == 0 {
		return []ServerVersion{}, nil
	}
	byID := make(map[string]int, len(rows))
	based := make(map[string]bool, len(rows))
	for i, r := range rows {
		byID[r.ID] = i
		if r.BaseVersionID != nil {
			based[*r.BaseVersionID] = true
		}
	}
	head := -1
	for i, r := range rows {
		if !based[r.ID] {
			if head >= 0 {
				return nil, errors.New("the copy of the server's line is not one chain")
			}
			head = i
		}
	}
	out := make([]ServerVersion, len(rows))
	n := len(rows)
	for i := head; i >= 0 && n > 0; {
		n--
		out[n] = rows[i]
		next := rows[i].BaseVersionID
		if next == nil {
			break
		}
		j, ok := byID[*next]
		if !ok {
			break
		}
		i = j
	}
	if n != 0 || out[0].BaseVersionID != nil {
		return nil, errors.New("the copy of the server's line is not one chain")
	}
	return out, nil
}

// applyLine makes the copy of the link's line the versions of the copy up
// to after, followed by versions, in tx, and sets the link's
// LatestVersionID to the last of them. With after nil the copy becomes
// versions. Versions already in the copy keep their files; new ones are
// stored without files. It returns the new copy, the first version first.
//
// A refresh calls it with what it read: after is the last version of the
// copy when the server's line continues it, nil when the server's line was
// read whole. A push calls it with each version the server accepted, after
// the version it was based on.
//
// It returns errCopyChanged when after is not in the copy, and
// ErrUnsupportedServer when the result is not one line in the order of its
// bases, which a server that keeps the spec never answers.
func applyLine(tx *gorm.DB, link *ProjectLink, after *string, versions []ServerVersion) ([]ServerVersion, error) {
	current, err := copyLine(tx, link.ID)
	if err != nil {
		return nil, err
	}
	var line []ServerVersion
	if after != nil {
		i := indexOf(current, *after)
		if i < 0 {
			return nil, fmt.Errorf("%w: version %s is not in it", errCopyChanged, local.ShortID(*after))
		}
		line = append(line, current[:i+1]...)
	}
	for _, v := range versions {
		v.LinkID = link.ID
		v.Manifest, v.Lock = "", ""
		line = append(line, v)
	}
	seen := make(map[string]bool, len(line))
	for i, v := range line {
		var want *string
		if i > 0 {
			want = &line[i-1].ID
		}
		if !sameID(v.BaseVersionID, want) || seen[v.ID] {
			return nil, fmt.Errorf("%w: the server's line is not in the order of its bases at version %s", ErrUnsupportedServer, local.ShortID(v.ID))
		}
		seen[v.ID] = true
	}

	var gone []string
	for _, v := range current {
		if !seen[v.ID] {
			gone = append(gone, v.ID)
		}
	}
	if len(gone) > 0 {
		if err := tx.Where("link_id = ? AND id IN ?", link.ID, gone).Delete(&ServerVersion{}).Error; err != nil {
			return nil, fmt.Errorf("deleting versions from the copy of the server's line: %w", err)
		}
	}
	had := make(map[string]bool, len(current))
	for _, v := range current {
		had[v.ID] = true
	}
	var added []ServerVersion
	for _, v := range line {
		if !had[v.ID] {
			added = append(added, v)
		}
	}
	if len(added) > 0 {
		if err := tx.CreateInBatches(added, 100).Error; err != nil {
			return nil, fmt.Errorf("adding versions to the copy of the server's line: %w", err)
		}
	}
	var latest *string
	if len(line) > 0 {
		id := line[len(line)-1].ID
		latest = &id
	}
	if err := tx.Model(&ProjectLink{}).Where("id = ?", link.ID).Update("latest_version_id", latest).Error; err != nil {
		return nil, fmt.Errorf("recording the server's latest version: %w", err)
	}
	link.LatestVersionID = latest
	return line, nil
}

// markRead records in tx that the link's line was read with success at
// now: SyncedAt, and Status "ok".
func markRead(tx *gorm.DB, link *ProjectLink, now time.Time) error {
	at := now.UTC()
	updates := map[string]any{"synced_at": at}
	if link.Status != linkOK {
		updates["status"] = linkOK
		updates["status_at"] = at
	}
	if err := tx.Model(&ProjectLink{}).Where("id = ?", link.ID).Updates(updates).Error; err != nil {
		return fmt.Errorf("recording the refresh of the link: %w", err)
	}
	link.SyncedAt = &at
	if link.Status != linkOK {
		link.Status, link.StatusAt = linkOK, &at
	}
	return nil
}

// markLink sets the link's Status in tx, and StatusAt when the status
// changes, so StatusAt says since when the project is gone or denied.
func markLink(tx *gorm.DB, linkID uuid.UUID, status string, now time.Time) error {
	err := tx.Model(&ProjectLink{}).Where("id = ? AND status <> ?", linkID, status).
		Updates(map[string]any{"status": status, "status_at": now.UTC()}).Error
	if err != nil {
		return fmt.Errorf("marking the link %s: %w", status, err)
	}
	return nil
}

// storeFiles stores the pixi.toml and pixi.lock of a version of the copy,
// in tx. The caller has checked them against the version's ID.
func storeFiles(tx *gorm.DB, linkID uuid.UUID, versionID, manifest, lock string) error {
	err := tx.Model(&ServerVersion{}).Where("link_id = ? AND id = ?", linkID, versionID).
		Updates(map[string]any{"manifest": manifest, "lock": lock}).Error
	if err != nil {
		return fmt.Errorf("storing the files of server version %s: %w", local.ShortID(versionID), err)
	}
	return nil
}

// clearLocalFiles empties, in tx, the files in every copy of the project's
// links of the versions that are on this machine: their files are in the
// version rows. A pull calls it in the transaction that records a version
// (RecordPulledVersion's then), and a rebase through VersionChanged.
func clearLocalFiles(tx *gorm.DB, projectID uuid.UUID) error {
	err := tx.Model(&ServerVersion{}).
		Where("link_id IN (?)", tx.Model(&ProjectLink{}).Select("id").Where("project_id = ?", projectID)).
		Where("id IN (?)", tx.Model(&local.ProjectVersion{}).Select("id").Where("project_id = ?", projectID)).
		Where("manifest <> ''").
		Updates(map[string]any{"manifest": "", "lock": ""}).Error
	if err != nil {
		return fmt.Errorf("emptying the files of pulled versions in the copy of the server's line: %w", err)
	}
	return nil
}

// localTags returns the project's tags on this machine, by name, read in
// tx. "latest" is not stored, so it is not among them.
func localTags(tx *gorm.DB, projectID uuid.UUID) (map[string]string, error) {
	var tags []local.ProjectTag
	if err := tx.Where("project_id = ?", projectID).Find(&tags).Error; err != nil {
		return nil, fmt.Errorf("reading the project's tags: %w", err)
	}
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		out[t.Name] = t.VersionID
	}
	return out, nil
}

// replaceTags records in tx where the server has each tag (server, by
// name; a name it lacks has no tag there). SyncedVersionID is left alone
// unless both sides agree now: the tag on the same version here and on the
// server, or on neither. Then it is that version, or nil. A row with
// neither version is deleted.
func replaceTags(tx *gorm.DB, link *ProjectLink, server map[string]string) error {
	here, err := localTags(tx, link.ProjectID)
	if err != nil {
		return err
	}
	var rows []ServerTag
	if err := tx.Where("link_id = ?", link.ID).Find(&rows).Error; err != nil {
		return fmt.Errorf("reading the server's tags: %w", err)
	}
	synced := make(map[string]*string, len(rows))
	for _, r := range rows {
		synced[r.Name] = r.SyncedVersionID
	}
	names := make(map[string]bool, len(rows)+len(server))
	for _, r := range rows {
		names[r.Name] = true
	}
	for name := range server {
		names[name] = true
	}
	if err := tx.Where("link_id = ?", link.ID).Delete(&ServerTag{}).Error; err != nil {
		return fmt.Errorf("replacing the server's tags: %w", err)
	}
	var out []ServerTag
	for name := range names {
		row := ServerTag{LinkID: link.ID, Name: name, SyncedVersionID: synced[name]}
		if v, ok := server[name]; ok {
			row.VersionID = &v
		}
		var mine *string
		if v, ok := here[name]; ok {
			mine = &v
		}
		if sameID(mine, row.VersionID) {
			row.SyncedVersionID = row.VersionID
		}
		if row.VersionID == nil && row.SyncedVersionID == nil {
			continue
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if err := tx.CreateInBatches(out, 100).Error; err != nil {
		return fmt.Errorf("recording the server's tags: %w", err)
	}
	return nil
}

// recordTagAgreed records in tx that this machine and the server agree on
// a tag: both have it on versionID, or, with versionID nil, neither has
// it. A push calls it for each tag it sent, and a pull for each tag it
// brought down or reset (https://github.com/nebari-dev/nebi/issues/733,
// "Tags"). versionID must be a version of the server's line.
func recordTagAgreed(tx *gorm.DB, linkID uuid.UUID, name string, versionID *string) error {
	if versionID == nil {
		if err := tx.Where("link_id = ? AND name = ?", linkID, name).Delete(&ServerTag{}).Error; err != nil {
			return fmt.Errorf("recording tag %q as agreed: %w", name, err)
		}
		return nil
	}
	row := ServerTag{LinkID: linkID, Name: name, VersionID: versionID, SyncedVersionID: versionID}
	if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&row).Error; err != nil {
		return fmt.Errorf("recording tag %q as agreed: %w", name, err)
	}
	return nil
}

// publicationKey is the reference a publication record is for.
type publicationKey struct{ host, repository, tag string }

func keyOf(p ServerPublication) publicationKey {
	return publicationKey{p.Host, p.Repository, p.Tag}
}

// replacePublications makes the copy of the link's publication records
// pubs, in tx. A record that this machine sent and that is still on the
// same version keeps SentHere.
func replacePublications(tx *gorm.DB, linkID uuid.UUID, pubs []ServerPublication) error {
	var old []ServerPublication
	if err := tx.Where("link_id = ?", linkID).Find(&old).Error; err != nil {
		return fmt.Errorf("reading the server's publication records: %w", err)
	}
	sent := make(map[publicationKey]string, len(old))
	for _, p := range old {
		if p.SentHere {
			sent[keyOf(p)] = p.VersionID
		}
	}
	if err := tx.Where("link_id = ?", linkID).Delete(&ServerPublication{}).Error; err != nil {
		return fmt.Errorf("replacing the server's publication records: %w", err)
	}
	if len(pubs) == 0 {
		return nil
	}
	out := make([]ServerPublication, len(pubs))
	for i, p := range pubs {
		p.LinkID = linkID
		v, ok := sent[keyOf(p)]
		p.SentHere = ok && v == p.VersionID
		out[i] = p
	}
	if err := tx.CreateInBatches(out, 100).Error; err != nil {
		return fmt.Errorf("recording the server's publication records: %w", err)
	}
	return nil
}

// putPublication records in tx a publication record the server now has,
// replacing the copy's record of the same reference. A push calls it with
// sentHere true for each record it set.
func putPublication(tx *gorm.DB, p ServerPublication) error {
	if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&p).Error; err != nil {
		return fmt.Errorf("recording the publication record of %s/%s:%s: %w", p.Host, p.Repository, p.Tag, err)
	}
	return nil
}

// removePublication deletes in tx the copy's record of a reference. A push
// calls it for each record it removed from the server.
func removePublication(tx *gorm.DB, linkID uuid.UUID, host, repository, tag string) error {
	err := tx.Where("link_id = ? AND host = ? AND repository = ? AND tag = ?", linkID, host, repository, tag).
		Delete(&ServerPublication{}).Error
	if err != nil {
		return fmt.Errorf("removing the publication record of %s/%s:%s: %w", host, repository, tag, err)
	}
	return nil
}

// deleteLink deletes a link with its copy of the line, its tags and its
// publication records, in tx. Nothing else changes, here or on the server.
func deleteLink(tx *gorm.DB, linkID uuid.UUID) error {
	for _, model := range []any{&ServerVersion{}, &ServerTag{}, &ServerPublication{}} {
		if err := tx.Where("link_id = ?", linkID).Delete(model).Error; err != nil {
			return fmt.Errorf("deleting the copy of link %s: %w", linkID, err)
		}
	}
	if err := tx.Where("id = ?", linkID).Delete(&ProjectLink{}).Error; err != nil {
		return fmt.Errorf("deleting link %s: %w", linkID, err)
	}
	return nil
}

// DeleteLinks deletes a project's links, with the copy of each server's
// line, its tags and its publication records. It is a local.DeleteHook: the
// composition roots pass it in local.Options.DeleteHooks, so the links go
// in the transaction that deletes the project. Nothing is deleted on a
// server.
func DeleteLinks(tx *gorm.DB, projectID uuid.UUID) error {
	var ids []uuid.UUID
	if err := tx.Model(&ProjectLink{}).Where("project_id = ?", projectID).Pluck("id", &ids).Error; err != nil {
		return fmt.Errorf("reading the project's server links: %w", err)
	}
	for _, id := range ids {
		if err := deleteLink(tx, id); err != nil {
			return err
		}
	}
	return nil
}

// CheckVersionDelete refuses the delete of a version that is in the copy
// of the server's line of one of the project's links, active or not, with
// an error that wraps local.ErrVersionOnServer: the automatic pull would
// bring it back (assumption 38 of
// https://github.com/nebari-dev/nebi/issues/733). Removing the link lifts
// the rule. It is a local.VersionDeleteCheck: the composition roots pass it
// in local.Options.VersionDeleteChecks.
func CheckVersionDelete(tx *gorm.DB, req local.DeleteVersionRequest) error {
	var urls []string
	err := tx.Model(&ProjectLink{}).
		Where("project_id = ? AND id IN (?)", req.ProjectID,
			tx.Model(&ServerVersion{}).Select("link_id").Where("id = ?", req.VersionID)).
		Order("server_url").Pluck("server_url", &urls).Error
	if err != nil {
		return fmt.Errorf("checking whether version %s is on a server: %w", local.ShortID(req.VersionID), err)
	}
	if len(urls) == 0 {
		return nil
	}
	return fmt.Errorf("%w: version %s is on %s; remove the link to delete it here", local.ErrVersionOnServer, local.ShortID(req.VersionID), urls[0])
}

// VersionChanged keeps the copies of the project's links right when
// sdk/local replaces or deletes a version. It is a local.VersionHook: the
// composition roots pass it in local.Options.VersionHooks, so it runs in
// the transaction that changes the version.
//
// Neither change touches what the copies hold about the server: a rebase
// moves and a delete removes only versions that are not in the server's
// line (CheckVersionDelete refuses the rest), the server's tags and
// records name versions of its line, and SyncedVersionID never names a
// version that is not on the server, so a rebase changes no tag's state.
// A rebase also records the server's versions that were missing here: on
// a rebase (newID set) their files are emptied in the copies, as a pull
// empties them, since the version rows hold them now.
func VersionChanged(tx *gorm.DB, projectID uuid.UUID, oldID, newID string) error {
	_ = oldID
	if newID == "" {
		return nil
	}
	return clearLocalFiles(tx, projectID)
}

// indexOf returns the index of the version id in line, or -1.
func indexOf(line []ServerVersion, id string) int {
	for i, v := range line {
		if v.ID == id {
			return i
		}
	}
	return -1
}

// sameID reports whether two optional version IDs are the same.
func sameID(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
