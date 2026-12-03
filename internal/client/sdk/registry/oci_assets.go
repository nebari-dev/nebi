package registry

import (
	"context"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/text/unicode/norm"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"
)

var _ AssetFetcher = (*ociRegistry)(nil)

// WriteAssets writes the asset files of a bundle published by an older
// client into dir, each at the path in its layer's title. pixi.toml and
// pixi.lock are not written. Every path is checked before anything is
// written, writes cannot leave dir, and no existing file is overwritten.
func (b *ociRegistry) WriteAssets(ctx context.Context, ref Ref, dir string) error {
	repo, bm, _, err := b.resolve(ctx, ref)
	if err != nil {
		return err
	}
	paths := make([]string, len(bm.assets))
	for i, a := range bm.assets {
		paths[i] = a.Annotations[ocispec.AnnotationTitle]
	}
	if err := validateAssetPaths(paths); err != nil {
		return fmt.Errorf("%w: unsafe asset path: %w", ErrNotNebiBundle, err)
	}
	if len(bm.assets) == 0 {
		return nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for i, a := range bm.assets {
		if err := b.writeAsset(ctx, repo, root, a, paths[i]); err != nil {
			return fmt.Errorf("asset %s: %w", paths[i], err)
		}
	}
	return nil
}

// writeAsset streams one asset to rel under root, checking it against its
// digest, and removes the file again when that fails.
func (b *ociRegistry) writeAsset(ctx context.Context, repo *remote.Repository, root *os.Root, desc ocispec.Descriptor, rel string) (err error) {
	name := filepath.FromSlash(rel)
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = root.Remove(name) // the write's error is the one to report
		}
	}()
	if desc.Size == 0 {
		// Some registries (Quay) refuse to serve the empty blob.
		if desc.Digest != digest.FromBytes(nil) {
			return fmt.Errorf("%w: empty but its digest is not", ErrBundleCorrupt)
		}
		return nil
	}
	rc, err := repo.Blobs().Fetch(ctx, desc)
	if err != nil {
		return b.mapError(ctx, err)
	}
	defer rc.Close()
	vr := content.NewVerifyReader(rc, desc)
	if _, err := io.Copy(f, vr); err != nil {
		return b.fetchError(ctx, err)
	}
	if err := vr.Verify(); err != nil {
		return b.fetchError(ctx, err)
	}
	return nil
}

// The path checks below are those today's import applies
// (internal/oci/pathsafety.go).

// windowsReserved are base names rejected on Windows filesystems regardless
// of extension. Matching is case-insensitive.
var windowsReserved = map[string]struct{}{
	"CON": {}, "PRN": {}, "AUX": {}, "NUL": {},
	"COM1": {}, "COM2": {}, "COM3": {}, "COM4": {}, "COM5": {},
	"COM6": {}, "COM7": {}, "COM8": {}, "COM9": {},
	"LPT1": {}, "LPT2": {}, "LPT3": {}, "LPT4": {}, "LPT5": {},
	"LPT6": {}, "LPT7": {}, "LPT8": {}, "LPT9": {},
}

var controlCharRE = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// windowsInvalidSegmentChars are characters a path segment must not
// contain on Windows. `:` is especially dangerous on NTFS due to
// alternate data streams (e.g. "file.txt:stream").
const windowsInvalidSegmentChars = `<>:"|?*`

// validateAssetPath checks a bundle asset's relative path for safety:
// no absolute paths, no . or .. segments, no null or control characters,
// not a core file name (pixi.toml / pixi.lock at the root), no
// Windows-hostile names, no trailing dot or space on any segment.
func validateAssetPath(p string) error {
	if p == "" {
		return fmt.Errorf("empty path")
	}
	if controlCharRE.MatchString(p) {
		return fmt.Errorf("contains null or control character")
	}
	// Windows drive letters (C:\foo).
	if len(p) >= 2 && p[1] == ':' {
		return fmt.Errorf("absolute path not allowed")
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return fmt.Errorf("absolute path not allowed")
	}
	// Bundle paths are POSIX.
	if strings.Contains(p, `\`) {
		return fmt.Errorf("backslash separator not allowed")
	}
	cleaned := path.Clean(p)
	if cleaned != p {
		return fmt.Errorf("non-canonical path")
	}
	for _, seg := range strings.Split(cleaned, "/") {
		if seg == "" {
			return fmt.Errorf("empty segment")
		}
		if seg == ".." {
			return fmt.Errorf("parent segment not allowed")
		}
		if seg == "." {
			return fmt.Errorf("current segment not allowed")
		}
		if strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return fmt.Errorf("segment %q ends with dot or space", seg)
		}
		if strings.ContainsAny(seg, windowsInvalidSegmentChars) {
			return fmt.Errorf("segment %q contains invalid character", seg)
		}
		base := seg
		if i := strings.Index(seg, "."); i >= 0 {
			base = seg[:i]
		}
		if _, reserved := windowsReserved[strings.ToUpper(base)]; reserved {
			return fmt.Errorf("segment %q is a reserved Windows name", seg)
		}
	}
	// Case-insensitive filesystems (Windows, default macOS) collapse
	// Pixi.toml onto the core pixi.toml.
	switch normalizeForCollision(cleaned) {
	case "pixi.toml", "pixi.lock":
		return fmt.Errorf("path %q collides with a core file", cleaned)
	}
	return nil
}

// normalizeForCollision returns a lowercased NFC form of p, since
// case-insensitive filesystems treat differently-cased paths as one file.
func normalizeForCollision(p string) string {
	return strings.ToLower(norm.NFC.String(p))
}

// validateAssetPaths checks each path and that no two collide.
func validateAssetPaths(paths []string) error {
	seen := make(map[string]string, len(paths))
	for _, p := range paths {
		if err := validateAssetPath(p); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		key := normalizeForCollision(p)
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("%s: case-insensitive collision with %s", p, prev)
		}
		seen[key] = p
	}
	return nil
}
