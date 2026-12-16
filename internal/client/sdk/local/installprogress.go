package local

// The progress of a pixi install, for the install stage of a job.
//
// pixi reports nothing a program can follow while it installs: with
// stderr not a terminal, as nebi runs it, it prints no progress bars and
// one line at the end, at every verbosity up to -vvvv, and it has no
// machine-readable output for install (probed with pixi 0.82.1, the
// minimum nebi runs, and 0.87.0). What it does leave is each installed
// package's own record in the environment, and both versions write them
// one by one during the install:
//
//   - a conda package: conda-meta/<name>-<version>-<build>.json, the
//     layout every conda installer writes, as each package is put in
//     place;
//   - a PyPI package: <name>-<version>.dist-info in site-packages (the
//     Python packaging standard), which pixi installs after every conda
//     package. Both versions download the PyPI packages first, with
//     nothing on disk, and then put them all in place within a moment.
//
// So the install stage counts the environment's records against the
// packages the lock resolves for this machine, and names the package that
// appeared last, with what the lock says of it. A package the lock
// records with no version (a PyPI package built from a local path, a
// conda package built from source) has no record to match and is not
// counted.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// installProgressEvery is how often an install's records are read.
var installProgressEvery = 500 * time.Millisecond

// condaRecordKey is the key of a conda package: the name of its
// conda-meta record.
func condaRecordKey(name, version, build string) string {
	return "conda/" + name + "-" + version + "-" + build + ".json"
}

// pypiNameRun is what a PyPI name normalizes: a run of -, _ and . is one
// - (PEP 503), and case is ignored.
var pypiNameRun = regexp.MustCompile(`[-_.]+`)

// pypiRecordKey is the key of a PyPI package: its normalized name and its
// version, ignoring case. The lock writes "ruamel-yaml" where the
// .dist-info directory is "ruamel_yaml-0.19.1.dist-info".
func pypiRecordKey(name, version string) string {
	return "pypi/" + strings.ToLower(pypiNameRun.ReplaceAllString(name, "-")) + "==" + strings.ToLower(version)
}

// distInfoKey is the key of a <name>-<version>.dist-info directory, ""
// for any other name. The name in it has its - escaped as _, so the first
// - ends it.
func distInfoKey(dir string) string {
	base, ok := strings.CutSuffix(dir, ".dist-info")
	if !ok {
		return ""
	}
	name, version, ok := strings.Cut(base, "-")
	if !ok || name == "" || version == "" {
		return ""
	}
	return pypiRecordKey(name, version)
}

// lockedPackages returns the conda and PyPI packages the lock resolves
// for the default environment on platform, by the key of their record;
// nil when the lock cannot be read or has none for platform.
func lockedPackages(lock, platform string) map[string]artifact.ResolvedPackage {
	if platform == "" {
		return nil
	}
	l, err := artifact.ReadLock(lock, platform)
	if err != nil {
		return nil
	}
	out := map[string]artifact.ResolvedPackage{}
	for _, pp := range l.Packages {
		if pp.Environment != "default" || pp.Platform != platform {
			continue
		}
		for _, p := range pp.Packages {
			switch {
			case p.Version == "":
			case p.Kind == artifact.KindConda && p.Build != "":
				out[condaRecordKey(p.Name, p.Version, p.Build)] = p
			case p.Kind == artifact.KindPyPI:
				out[pypiRecordKey(p.Name, p.Version)] = p
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// installWatch follows the records of an environment being installed and
// reports them as the job's progress.
type installWatch struct {
	env    string
	want   map[string]artifact.ResolvedPackage
	seen   map[string]bool
	last   jobs.Progress
	report func(jobs.Progress)
}

// watchInstall reports the progress of the install of lock into dir's
// default environment, every installProgressEvery, until the returned stop
// is called; stop reports the progress once more and waits for the watch
// to end. It does nothing when the lock resolves no package for platform.
func watchInstall(ctx context.Context, dir, lock, platform string) (stop func()) {
	want := lockedPackages(lock, platform)
	if want == nil {
		return func() {}
	}
	w := &installWatch{
		env:    filepath.Join(envsDir(dir), "default"),
		want:   want,
		seen:   map[string]bool{},
		report: func(p jobs.Progress) { jobs.ReportProgress(ctx, p) },
	}
	// The records already there count as done: an install that updates
	// an environment puts in place only the packages that changed.
	w.read(false)
	done := make(chan struct{})
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		t := time.NewTicker(installProgressEvery)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				w.read(true)
			}
		}
	}()
	return func() {
		close(done)
		<-ended
		w.read(true)
	}
}

// records returns the records in the environment, by key, with the
// directory entry of each. site-packages is lib/pythonX.Y/site-packages,
// or Lib/site-packages on Windows; a conda Python also links
// lib/python3.1 to lib/python3.12, so a record can be listed twice.
func (w *installWatch) records() map[string]os.DirEntry {
	out := map[string]os.DirEntry{}
	if entries, err := os.ReadDir(filepath.Join(w.env, "conda-meta")); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				out["conda/"+e.Name()] = e
			}
		}
	}
	sites, _ := filepath.Glob(filepath.Join(w.env, "lib", "python*", "site-packages"))
	sites = append(sites, filepath.Join(w.env, "Lib", "site-packages"))
	for _, site := range sites {
		entries, err := os.ReadDir(site)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if k := distInfoKey(e.Name()); k != "" && e.IsDir() {
				out[k] = e
			}
		}
	}
	return out
}

// read reads the records and reports the progress when it changed. With
// named, the package is the one of the new records that was written last.
func (w *installWatch) read(named bool) {
	var (
		newest     *artifact.ResolvedPackage
		newestTime time.Time
	)
	done := 0
	for key, e := range w.records() {
		p, ok := w.want[key]
		if !ok {
			continue
		}
		done++
		if w.seen[key] {
			continue
		}
		w.seen[key] = true
		if !named {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if newest == nil || info.ModTime().After(newestTime) {
			newest, newestTime = &p, info.ModTime()
		}
	}
	next := jobs.Progress{Done: done, Total: len(w.want), Package: w.last.Package}
	if newest != nil {
		next.Package = &jobs.ProgressPackage{Name: newest.Name, Version: newest.Version, Kind: string(newest.Kind), Channel: newest.Channel, Size: newest.Size}
	}
	if next.Done == w.last.Done && next.Package == w.last.Package && w.last.Total != 0 {
		return
	}
	w.last = next
	w.report(next)
}
