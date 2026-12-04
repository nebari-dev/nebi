package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/unicode/norm"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/registry/remote"
)

var _ AssetFetcher = (*ociRegistry)(nil)

// maxAssetBytes caps the total size of the assets WriteAssets writes, as
// today's server-side import caps a bundle (internal/service/project_import.go).
const maxAssetBytes = 5 << 30

// assetConcurrency bounds the assets WriteAssets fetches at once, as
// today's import does (internal/oci, defaultConcurrency). The fetches share
// the session's token.
const assetConcurrency = 8

// WriteAssets writes the asset files of a bundle published by an older
// client into dir, which must exist, each at the path in its layer's title.
// pixi.toml and pixi.lock are not written. Every path is checked, and the
// sizes the manifest declares are added up against maxAssetBytes, before
// anything is written. Writes cannot leave dir, and no existing file is
// overwritten. When it fails, the files and directories it made are
// removed again, so dir is as it was.
func (b *ociRegistry) WriteAssets(ctx context.Context, ref Ref, dir string) (err error) {
	repo, bm, _, err := b.resolve(ctx, ref)
	if err != nil {
		return err
	}
	paths := make([]string, len(bm.assets))
	var total int64
	for i, a := range bm.assets {
		paths[i] = a.Annotations[ocispec.AnnotationTitle]
		if a.Size < 0 {
			return fmt.Errorf("%w: asset %s has a negative size", ErrNotNebiBundle, paths[i])
		}
		// Compared with what is left, so a huge declared size can't wrap.
		if a.Size > maxAssetBytes-total {
			return fmt.Errorf("%w: the assets are over %d bytes", ErrBundleTooLarge, int64(maxAssetBytes))
		}
		total += a.Size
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
	// What this call made, in the order it made it, removed newest first
	// when it fails. The directories come first, so every file is removed
	// before the directory that holds it.
	var made []string
	var mu sync.Mutex
	defer func() {
		if err != nil {
			for i := len(made) - 1; i >= 0; i-- {
				_ = root.Remove(made[i]) // the write's error is the one to report
			}
		}
	}()
	names := make([]string, len(bm.assets))
	for i := range bm.assets {
		names[i] = filepath.FromSlash(paths[i])
		if err := mkdirs(root, filepath.Dir(names[i]), &made); err != nil {
			return fmt.Errorf("asset %s: %w", paths[i], err)
		}
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(assetConcurrency)
	for i, a := range bm.assets {
		g.Go(func() error {
			f, err := root.OpenFile(names[i], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return fmt.Errorf("asset %s: %w", paths[i], err)
			}
			mu.Lock()
			made = append(made, names[i])
			mu.Unlock()
			err = b.writeAsset(gctx, repo, f, a)
			// Closed before the cleanup runs, which can't remove an open
			// file on Windows.
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return fmt.Errorf("asset %s: %w", paths[i], err)
			}
			return nil
		})
	}
	return g.Wait()
}

// mkdirs makes rel and its missing parents under root, adding each
// directory it makes to made.
func mkdirs(root *os.Root, rel string, made *[]string) error {
	if rel == "." {
		return nil
	}
	if err := mkdirs(root, filepath.Dir(rel), made); err != nil {
		return err
	}
	if _, err := root.Lstat(rel); !errors.Is(err, fs.ErrNotExist) {
		return err // nil when it exists
	}
	if err := root.Mkdir(rel, 0o755); err != nil {
		return err
	}
	*made = append(*made, rel)
	return nil
}

// writeAsset streams one asset into f, checking it against its digest.
func (b *ociRegistry) writeAsset(ctx context.Context, repo *remote.Repository, f io.Writer, desc ocispec.Descriptor) error {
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
