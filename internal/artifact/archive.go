package artifact

import (
	"archive/zip"
	"fmt"
	"io"
	"regexp"
	"time"
)

// ShortVersionIDLength is the length of the short form of a version ID
// used in archive names. It matches the client's short IDs.
const ShortVersionIDLength = 7

// ArchiveContentType is the media type of a download archive.
const ArchiveContentType = "application/zip"

var unsafeFileNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// ArchiveName returns the file name of a version's download archive,
// "<project>-<short version ID>.zip", where the short ID is the first
// ShortVersionIDLength characters of versionID. A project name that
// passes CheckProjectName is used as it is; any other character than
// letters, digits, '.', '_' and '-' is replaced by '-', so the name is
// always safe in a Content-Disposition header and on disk.
func ArchiveName(project, versionID string) string {
	short := versionID
	if len(short) > ShortVersionIDLength {
		short = short[:ShortVersionIDLength]
	}
	project = unsafeFileNameChars.ReplaceAllString(project, "-")
	if project == "" {
		project = "project"
	}
	return project + "-" + unsafeFileNameChars.ReplaceAllString(short, "-") + ".zip"
}

// WriteArchive writes a version's download archive to w: a zip with
// pixi.toml and pixi.lock, in that order, at the top level. It is not the
// installed environment. pixi.lock is left out when lock is empty.
//
// Both entries carry created, the version's creation time, as their
// modification time (in UTC, so the time zone of created plays no part),
// mode 0644 and Deflate compression, so the same version always gives the
// same bytes from the same nebi build. A different Go release could
// compress differently; the files inside stay the same.
func WriteArchive(w io.Writer, manifest, lock string, created time.Time) error {
	zw := zip.NewWriter(w)
	entries := []struct{ name, content string }{{ManifestFile, manifest}, {LockFile, lock}}
	for _, e := range entries {
		if e.name == LockFile && e.content == "" {
			continue
		}
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: created.UTC()}
		h.SetMode(0o644)
		f, err := zw.CreateHeader(h)
		if err != nil {
			return fmt.Errorf("write %s to the archive: %w", e.name, err)
		}
		if _, err := io.WriteString(f, e.content); err != nil {
			return fmt.Errorf("write %s to the archive: %w", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("finish the archive: %w", err)
	}
	return nil
}
