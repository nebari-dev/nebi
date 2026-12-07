package local

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ShortIDLength is how many characters of a version ID the UI and CLI show.
const ShortIDLength = 7

// minPrefixLength is the shortest version ID prefix resolveRef accepts.
const minPrefixLength = 4

// newestFirst orders versions newest first. CreatedAt is strictly
// increasing per project (see nextCreatedAt); the ID only breaks ties
// between versions written by other code, such as tests.
const newestFirst = "created_at DESC, id DESC"

var idPrefixPattern = regexp.MustCompile(`^[0-9a-f]{1,64}$`)

// newVersionID computes the ID of a version: the SHA-256, in hex, of its
// base version ID, pixi.toml, pixi.lock, author and creation time in Unix
// microseconds. Like a git commit, it covers history as well as content,
// so an unchanged copy of an older version gets an ID of its own. It is
// called once, when the version is recorded, and the ID is stored; nothing
// recomputes it from a stored row.
func newVersionID(base *string, spec EnvironmentSpecification, author string, createdAt time.Time) string {
	baseID := ""
	if base != nil {
		baseID = *base
	}
	h := sha256.New()
	// Each field is length-prefixed, so no two different inputs encode to
	// the same bytes.
	for _, f := range []string{baseID, spec.Manifest, spec.Lock, author, strconv.FormatInt(createdAt.UnixMicro(), 10)} {
		fmt.Fprintf(h, "%d:%s", len(f), f)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ShortID is the first ShortIDLength characters of a version ID.
func ShortID(id string) string {
	if len(id) <= ShortIDLength {
		return id
	}
	return id[:ShortIDLength]
}

// nextCreatedAt is the creation time of a new version of the project: now,
// in UTC at microsecond precision, or one microsecond after the project's
// newest version when the clock has not moved past it (for example after
// it was set back). A new version is then always the latest one.
func nextCreatedAt(tx *gorm.DB, projectID uuid.UUID, now time.Time) (time.Time, error) {
	now = now.UTC().Truncate(time.Microsecond)
	newest, err := latestVersion(tx, projectID, "id", "created_at")
	if err != nil {
		return time.Time{}, err
	}
	if newest != nil && !now.After(newest.CreatedAt) {
		return newest.CreatedAt.UTC().Add(time.Microsecond), nil
	}
	return now, nil
}

// resolveRef returns the ID of the version of p that ref names: "latest",
// a tag, or a version ID or a prefix of one of at least minPrefixLength
// characters, in that order, so a tag that looks like a prefix names its
// own version. It returns ErrAmbiguousVersion when a prefix matches more
// than one version.
func resolveRef(tx *gorm.DB, p *Project, ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("%w: name a version by tag or ID", ErrInvalidRequest)
	}
	if ref == LatestTag {
		v, err := latestVersion(tx, p.ID, "id")
		if err != nil {
			return "", err
		}
		if v == nil {
			return "", fmt.Errorf("%w: project %s has no versions", ErrNotFound, p.Name)
		}
		return v.ID, nil
	}
	var tags []ProjectTag
	if err := tx.Where("project_id = ? AND name = ?", p.ID, ref).Find(&tags).Error; err != nil {
		return "", fmt.Errorf("reading tag %q: %w", ref, err)
	}
	if len(tags) > 0 {
		return tags[0].VersionID, nil
	}
	prefix := strings.ToLower(ref)
	if !idPrefixPattern.MatchString(prefix) {
		return "", fmt.Errorf("%w: no tag or version %q in project %s", ErrNotFound, ref, p.Name)
	}
	if len(prefix) < minPrefixLength {
		return "", fmt.Errorf("%w: %q is too short: use at least %d characters of a version ID", ErrInvalidRequest, ref, minPrefixLength)
	}
	var ids []string
	if err := tx.Model(&ProjectVersion{}).Where("project_id = ? AND id LIKE ?", p.ID, prefix+"%").
		Limit(2).Pluck("id", &ids).Error; err != nil {
		return "", fmt.Errorf("reading version %s: %w", prefix, err)
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("%w: no tag or version %q in project %s", ErrNotFound, ref, p.Name)
	case 1:
		return ids[0], nil
	default:
		return "", fmt.Errorf("%w: %q matches more than one version of project %s; use more characters", ErrAmbiguousVersion, ref, p.Name)
	}
}
