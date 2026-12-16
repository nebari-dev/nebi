// Command fakepixi stands in for pixi in the tests of the built nebi
// binary (cmd/nebi-cli) and in the client app's end-to-end tests
// (frontend/e2e-client): it solves nothing and installs nothing, and
// finishes at once. A test can also hold an install running, to see a job
// while it runs:
//
//   - pixi --version prints the version the test builds it with.
//   - pixi lock writes a pixi.lock in the working directory, made up from
//     the pixi.toml there (see lockFor): a lock nebi can read, so the
//     screens that show resolved packages have some. With
//     FAKEPIXI_WAIT_FOR set, it first waits until that file exists.
//   - pixi lock --check succeeds and does nothing.
//   - pixi install makes .pixi/envs/default, as pixi does, so the project
//     counts as installed, with a conda-meta record for each conda package
//     of the lock, as conda installers write them. It finishes at once,
//     unless the working directory (the project's) holds a file named
//     .e2e-hold. Then it writes a line of output and the next record every
//     200 ms until that file is removed, and then writes the rest and
//     succeeds; or it fails once a file named .e2e-fail is there. A cancel
//     stops it, as it stops pixi.
package main

import (
	"crypto/md5" //nolint:gosec // a made-up checksum in a test fixture
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// version is set by the test with -ldflags "-X main.version=...".
var version = "0.0.0"

const (
	holdFile = ".e2e-hold"
	failFile = ".e2e-fail"
)

func main() {
	args := os.Args[1:]
	switch {
	case slices.Equal(args, []string{"--version"}):
		fmt.Printf("pixi %s\n", version)
	case len(args) > 0 && args[0] == "lock" && slices.Contains(args, "--check"):
	case len(args) > 0 && args[0] == "lock":
		if wait := os.Getenv("FAKEPIXI_WAIT_FOR"); wait != "" {
			for !exists(wait) {
				time.Sleep(20 * time.Millisecond)
			}
		}
		manifest, err := os.ReadFile("pixi.toml")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		lock, err := lockFor(string(manifest))
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:   × "+err.Error())
			os.Exit(1)
		}
		if err := os.WriteFile("pixi.lock", []byte(lock), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case len(args) > 0 && args[0] == "install":
		os.Exit(install())
	default:
		fmt.Fprintf(os.Stderr, "fakepixi: unexpected arguments %q\n", args)
		os.Exit(2)
	}
}

// install holds while the working directory has .e2e-hold, and returns
// the exit code.
func install() int {
	meta := filepath.Join(".pixi", "envs", "default", "conda-meta")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	records := lockedRecords()
	code := runInstall(meta, records)
	if code == 0 {
		for _, r := range records {
			if err := writeRecord(meta, r); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
	}
	return code
}

// lockedRecords returns the conda-meta record names of the conda packages
// of pixi.lock's default environment, in the order of the lock, each once:
// <name>-<version>-<build>.json.
func lockedRecords() []string {
	content, err := os.ReadFile("pixi.lock")
	if err != nil {
		return nil
	}
	lock, err := artifact.ReadLock(string(content), "")
	if err != nil {
		return nil
	}
	var out []string
	for _, pp := range lock.Packages {
		if pp.Environment != "default" {
			continue
		}
		for _, p := range pp.Packages {
			name := p.Name + "-" + p.Version + "-" + p.Build + ".json"
			if p.Kind == artifact.KindConda && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// writeRecord writes a conda-meta record, as a conda installer does once
// the package is in place.
func writeRecord(meta, name string) error {
	return os.WriteFile(filepath.Join(meta, name), []byte("{}\n"), 0o644)
}

func runInstall(meta string, records []string) int {
	if !exists(holdFile) {
		return 0
	}
	packages := []string{"python", "numpy", "pandas", "scipy", "matplotlib"}
	fmt.Println(" INFO pixi_core::install: installing environment 'default'")
	for step := 0; exists(holdFile); step++ {
		if exists(failFile) {
			fmt.Fprintln(os.Stderr, "Error:   × failed to fetch "+packages[step%len(packages)])
			fmt.Fprintln(os.Stderr, "  ╰─> connection closed before message completed")
			return 1
		}
		fmt.Printf(" INFO rattler::install: downloading %s (step %d)\n", packages[step%len(packages)], step+1)
		// One package more is in place each step, leaving the last for
		// the end, so a held install shows some done and some to go.
		if step < len(records)-1 {
			if err := writeRecord(meta, records[step]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	fmt.Println(" INFO rattler::install: linked every package into .pixi/envs/default")
	return 0
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}

// lockFor makes up a version 6 lock for a pixi.toml: on every platform,
// one conda package per requested conda package, at a version read off its
// constraint (">=2.0" is 2.0.0, "3.12.*" is 3.12.0, anything else 1.0.0),
// and two packages nobody asked for, one of them without a size. Nothing
// is solved: the same pixi.toml always gets the same lock, and a changed
// constraint a changed package.
func lockFor(content string) (string, error) {
	manifest, err := artifact.ParseManifest(content)
	if err != nil {
		return "", err
	}
	channel := "https://conda.anaconda.org/conda-forge/"
	if len(manifest.Channels) > 0 && strings.Contains(manifest.Channels[0].Name, "://") {
		channel = strings.TrimSuffix(manifest.Channels[0].Name, "/") + "/"
	} else if len(manifest.Channels) > 0 {
		channel = "https://conda.anaconda.org/" + manifest.Channels[0].Name + "/"
	}

	type pkg struct {
		name, version string
		size          int
	}
	pkgs := []pkg{{"libfake", "1.0.0", 0}, {"openssl", "3.6.5", 3_100_000}}
	for _, dep := range manifest.Dependencies {
		if dep.Kind != artifact.KindConda || dep.Name == "libfake" || dep.Name == "openssl" {
			continue
		}
		pkgs = append(pkgs, pkg{dep.Name, versionOf(dep.Version), 1_000_000 + 250_000*len(dep.Name)})
	}
	slices.SortFunc(pkgs, func(a, b pkg) int { return strings.Compare(a.name, b.name) })

	var b strings.Builder
	b.WriteString("version: 6\nenvironments:\n  default:\n    channels:\n    - url: " + channel + "\n    packages:\n")
	url := func(platform string, p pkg) string {
		return fmt.Sprintf("%s%s/%s-%s-h0000000_0.conda", channel, platform, p.name, p.version)
	}
	for _, platform := range manifest.Platforms {
		b.WriteString("      " + platform + ":\n")
		for _, p := range pkgs {
			b.WriteString("      - conda: " + url(platform, p) + "\n")
		}
	}
	b.WriteString("packages:\n")
	for _, p := range pkgs {
		for _, platform := range slices.Sorted(slices.Values(manifest.Platforms)) {
			u := url(platform, p)
			sum := sha256.Sum256([]byte(u))
			short := md5.Sum([]byte(u)) //nolint:gosec // a made-up checksum in a test fixture
			b.WriteString("- conda: " + u + "\n")
			b.WriteString("  sha256: " + hex.EncodeToString(sum[:]) + "\n")
			b.WriteString("  md5: " + hex.EncodeToString(short[:]) + "\n")
			b.WriteString("  license: BSD-3-Clause\n")
			if p.size > 0 {
				fmt.Fprintf(&b, "  size: %d\n", p.size)
			}
			b.WriteString("  timestamp: 1770939786096\n")
		}
	}
	return b.String(), nil
}

// versionOf is the version lockFor gives a package with this constraint.
func versionOf(constraint string) string {
	digits := strings.TrimLeft(constraint, "<>=!~ ")
	digits = strings.TrimSuffix(digits, ".*")
	if end := strings.IndexAny(digits, ", |*"); end >= 0 {
		digits = digits[:end]
	}
	parts := strings.Split(digits, ".")
	for _, part := range parts {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return "1.0.0"
		}
	}
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	return strings.Join(parts, ".")
}
