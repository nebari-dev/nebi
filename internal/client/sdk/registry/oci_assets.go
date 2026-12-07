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
	"slices"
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
// overwritten. When it fails or ctx is cancelled, the files and
// directories it made, and anything in a directory it made, are removed
// again, so dir is as it was.
func (b *ociRegistry) WriteAssets(ctx context.Context, ref Ref, dir string) (err error) {
	repo, bm, _, err := b.resolve(ctx, ref)
	if err != nil {
		return err
	}
	paths := make([]string, len(bm.assets))
	var total int64
	for i, a := range bm.assets {
		paths[i] = a.Annotations[ocispec.AnnotationTitle]
		// classify refused negative sizes. Compared with what is left, so
		// a huge declared size can't wrap.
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
	// What this call made, removed again when it fails.
	var dirs, files []string
	var mu sync.Mutex
	defer func() {
		if err != nil {
			removeMade(root, dirs, files)
		}
	}()
	if err := makeDirs(ctx, root, paths, &dirs); err != nil {
		return err
	}
	names := make([]string, len(bm.assets))
	for i := range paths {
		names[i] = filepath.FromSlash(paths[i])
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(assetConcurrency)
	for i, a := range bm.assets {
		g.Go(func() error {
			// An empty asset makes no request that would notice that ctx
			// is cancelled, or that another asset failed, and a manifest
			// can list thousands of them.
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := gctx.Err(); err != nil {
				return err
			}
			f, err := root.OpenFile(names[i], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return fmt.Errorf("asset %s: %w", paths[i], err)
			}
			mu.Lock()
			files = append(files, names[i])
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
	if err := g.Wait(); err != nil {
		return err
	}
	// The last asset may have been an empty one, written just before ctx
	// was cancelled.
	return ctx.Err()
}

// makeDirs makes the directories the files at paths go in, under root,
// and adds each one it makes to made, parents first. A call under root
// re-opens every parent of the path it is given, so making each directory
// that way would cost time quadratic in its depth. makeDirs keeps an
// os.Root open for each directory on the way to the one it is in, and
// visits the directories in order, so each one costs a few calls.
func makeDirs(ctx context.Context, root *os.Root, paths []string, made *[]string) (err error) {
	var dirs []string
	for _, p := range paths {
		if d := path.Dir(p); d != "." {
			dirs = append(dirs, d)
		}
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)
	// roots[i] holds open the directory that names[:i+1] makes up.
	var names []string
	var roots []*os.Root
	defer func() {
		for _, r := range roots {
			if closeErr := r.Close(); err == nil {
				err = closeErr
			}
		}
	}()
	for _, d := range dirs {
		segs := strings.Split(d, "/")
		n := 0
		for n < len(names) && n < len(segs) && names[n] == segs[n] {
			n++
		}
		for len(roots) > n {
			last := len(roots) - 1
			if err := roots[last].Close(); err != nil {
				return err
			}
			roots, names = roots[:last], names[:last]
		}
		for _, seg := range segs[n:] {
			if err := ctx.Err(); err != nil {
				return err
			}
			parent := root
			if len(roots) > 0 {
				parent = roots[len(roots)-1]
			}
			rel := filepath.Join(filepath.Join(names...), seg)
			if _, err := parent.Lstat(seg); errors.Is(err, fs.ErrNotExist) {
				if err := parent.Mkdir(seg, 0o755); err != nil {
					return fmt.Errorf("asset directory %s: %w", rel, err)
				}
				*made = append(*made, rel)
			} else if err != nil {
				return fmt.Errorf("asset directory %s: %w", rel, err)
			}
			r, err := parent.OpenRoot(seg)
			if err != nil {
				return fmt.Errorf("asset directory %s: %w", rel, err)
			}
			roots, names = append(roots, r), append(names, seg)
		}
	}
	return nil
}

// removeMade removes the directories and files WriteAssets made. A
// directory is removed with everything in it, and what is in a directory
// it made is not removed on its own: removing each entry by its path would
// re-open every parent again.
func removeMade(root *os.Root, dirs, files []string) {
	madeDir := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		madeDir[d] = true
	}
	// The errors are dropped: the write's error is the one to report.
	for _, f := range files {
		if !madeDir[filepath.Dir(f)] {
			_ = root.Remove(f)
		}
	}
	for _, d := range dirs {
		if !madeDir[filepath.Dir(d)] {
			_ = root.RemoveAll(d)
		}
	}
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
		return b.blobError(ctx, desc, err)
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
// (internal/oci/pathsafety.go), with caps on a path's length and depth.

// maxAssetPathBytes and maxAssetPathDepth cap an asset's path. Without
// them a manifest can name a path millions of directories deep, and
// makeDirs holds an os.Root open for each level of the path it is in.
// Today's import fails on such a path once it passes PATH_MAX, which is
// 1024 bytes on macOS.
const (
	maxAssetPathBytes = 1024
	maxAssetPathDepth = 64
)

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
// Windows-hostile names, no trailing dot or space on any segment, and no
// more than maxAssetPathBytes long or maxAssetPathDepth segments deep.
func validateAssetPath(p string) error {
	if p == "" {
		return fmt.Errorf("empty path")
	}
	if len(p) > maxAssetPathBytes {
		return fmt.Errorf("longer than %d bytes", maxAssetPathBytes)
	}
	if strings.Count(p, "/") >= maxAssetPathDepth {
		return fmt.Errorf("more than %d segments", maxAssetPathDepth)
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

// validateAssetPaths checks each path, that no two collide, and that no
// path is also a directory another path is in (a and a/b): makeDirs would
// make the directory, and the file could not be written.
func validateAssetPaths(paths []string) error {
	seen := make(map[string]string, len(paths))
	for _, p := range paths {
		if err := validateAssetPath(p); err != nil {
			return fmt.Errorf("%s: %w", quoted(p), err)
		}
		key := normalizeForCollision(p)
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("%s: case-insensitive collision with %s", quoted(p), quoted(prev))
		}
		seen[key] = p
	}
	for _, p := range paths {
		key := normalizeForCollision(p)
		for i := strings.LastIndexByte(key, '/'); i > 0; i = strings.LastIndexByte(key[:i], '/') {
			if prev, ok := seen[key[:i]]; ok {
				return fmt.Errorf("%s: in a directory that collides with the file %s", quoted(p), quoted(prev))
			}
		}
	}
	return nil
}
