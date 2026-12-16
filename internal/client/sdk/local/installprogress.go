package local

// The progress of a pixi install, for the install stage of a job.
//
// pixi reports nothing a program can follow while it installs: with
// stderr not a terminal, as nebi runs it, it prints no progress bars and
// one line at the end, at every verbosity up to -vvvv, and it has no
// machine-readable output for install (probed with pixi 0.82.1, the
// minimum nebi runs, and 0.87.0). What it does leave is the conda prefix's
// own record of what is installed: as each conda package is put in place,
// a conda-meta/<name>-<version>-<build>.json record appears in the
// environment, the layout every conda installer writes. Both versions
// write them one by one during the install, so the install stage counts
// the environment's records against the packages the lock resolves for
// this machine, and names the package that appeared last, with what the
// lock says of it. PyPI packages have no such record and are not counted.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// installProgressEvery is how often an install's conda-meta is read.
var installProgressEvery = 500 * time.Millisecond

// installedRecordName is the conda-meta record of a conda package.
func installedRecordName(p artifact.ResolvedPackage) string {
	return p.Name + "-" + p.Version + "-" + p.Build + ".json"
}

// lockedCondaPackages returns the conda packages the lock resolves for the
// default environment on platform, by the name of their conda-meta record;
// nil when the lock cannot be read or has none for platform.
func lockedCondaPackages(lock, platform string) map[string]artifact.ResolvedPackage {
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
			if p.Kind != artifact.KindConda || p.Version == "" || p.Build == "" {
				continue
			}
			out[installedRecordName(p)] = p
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// installWatch follows the conda-meta records of an environment being
// installed and reports them as the job's progress.
type installWatch struct {
	dir    string
	want   map[string]artifact.ResolvedPackage
	seen   map[string]bool
	last   jobs.Progress
	report func(jobs.Progress)
}

// watchInstall reports the progress of the install of lock into dir's
// default environment, every installProgressEvery, until the returned stop
// is called; stop reports the progress once more and waits for the watch
// to end. It does nothing when the lock resolves no conda package for
// platform.
func watchInstall(ctx context.Context, dir, lock, platform string) (stop func()) {
	want := lockedCondaPackages(lock, platform)
	if want == nil {
		return func() {}
	}
	w := &installWatch{
		dir:    filepath.Join(envsDir(dir), "default", "conda-meta"),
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

// read reads the records and reports the progress when it changed. With
// named, the package is the one of the new records that was written last.
func (w *installWatch) read(named bool) {
	entries, err := os.ReadDir(w.dir)
	if err != nil && !os.IsNotExist(err) {
		return
	}
	var (
		newest     *artifact.ResolvedPackage
		newestTime time.Time
	)
	done := 0
	for _, e := range entries {
		name := e.Name()
		p, ok := w.want[name]
		if !ok || !strings.HasSuffix(name, ".json") {
			continue
		}
		done++
		if w.seen[name] {
			continue
		}
		w.seen[name] = true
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
		next.Package = &jobs.ProgressPackage{Name: newest.Name, Version: newest.Version, Channel: newest.Channel, Size: newest.Size}
	}
	if next.Done == w.last.Done && next.Package == w.last.Package && w.last.Total != 0 {
		return
	}
	w.last = next
	w.report(next)
}
