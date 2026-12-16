package local

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// progressLock is a pixi.lock (format 7, as pixi 0.82.1 and 0.87.0 write
// it) with two conda packages and two PyPI ones for linux-64.
const progressLock = `version: 7
platforms:
- name: linux-64
environments:
  default:
    channels:
    - url: https://conda.anaconda.org/conda-forge/
    indexes:
    - https://pypi.org/simple
    packages:
      linux-64:
      - conda: https://conda.anaconda.org/conda-forge/linux-64/bzip2-1.0.8-h4bc722e_7.conda
      - conda: https://conda.anaconda.org/conda-forge/linux-64/numpy-2.1.3-py312h58c1407_0.conda
      - pypi: https://files.pythonhosted.org/packages/b7/ce/six-1.17.0-py2.py3-none-any.whl
      - pypi: https://files.pythonhosted.org/packages/b8/0c/ruamel_yaml-0.19.1-py3-none-any.whl
packages:
- conda: https://conda.anaconda.org/conda-forge/linux-64/bzip2-1.0.8-h4bc722e_7.conda
  sha256: 5ced96500d945fb286c9c838e54fa759aa04a7129c59800f0846b4335cee770d
  md5: 62ee74e96c5ebb0af99386de58cf9553
  size: 252783
- conda: https://conda.anaconda.org/conda-forge/linux-64/numpy-2.1.3-py312h58c1407_0.conda
  sha256: e4c14f71588a5627a6935d3e7d9ca78a8387229ec8ebc91616b0988ce57ba0dc
  md5: dfdbc12e6d81889ba4c494a23f23eba8
  size: 8388608
- pypi: https://files.pythonhosted.org/packages/b7/ce/six-1.17.0-py2.py3-none-any.whl
  name: six
  version: 1.17.0
  sha256: 4721f391ed90541fddacab5acf947aa0d3dc7d27b2e1e8eda2be8970586c3274
- pypi: https://files.pythonhosted.org/packages/b8/0c/ruamel_yaml-0.19.1-py3-none-any.whl
  name: ruamel-yaml
  version: 0.19.1
  sha256: 0c6f2bd2e8e0fdd1a4ec2a71aaf0e2f9d9e1c8fc4a2a59af1d6b6b1b0f6f0a1b
`

func writeRecord(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An install reports the packages of the lock whose record is in the
// environment, a record from an earlier install included, and names the
// one that appeared last: a conda package by its conda-meta record, a
// PyPI one by its .dist-info directory, whose name is normalized as pip
// writes it. A record the lock does not hold, or of another version, is
// not counted, and a .dist-info listed twice (through conda Python's
// lib/python3.1 link) counts once. The progress is cleared with the next
// stage.
func TestWatchInstallReportsProgress(t *testing.T) {
	old := installProgressEvery
	installProgressEvery = 5 * time.Millisecond
	t.Cleanup(func() { installProgressEvery = old })

	dir := t.TempDir()
	meta := filepath.Join(dir, ".pixi", "envs", "default", "conda-meta")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRecord(t, meta, "bzip2-1.0.8-h4bc722e_7.json")
	writeRecord(t, meta, "zlib-1.3.1-hb9d3cd8_2.json")
	lib := filepath.Join(dir, ".pixi", "envs", "default", "lib")
	site := filepath.Join(lib, "python3.12", "site-packages")
	for _, d := range []string{"six-1.16.0.dist-info", "six_tests", "pip-24.0.dist-info"} {
		if err := os.MkdirAll(filepath.Join(site, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("python3.12", filepath.Join(lib, "python3.1")); err != nil {
		t.Fatal(err)
	}

	runner := jobs.NewMemory(jobs.Options{})
	t.Cleanup(runner.Close)
	step := make(chan struct{})
	job, err := runner.Submit(context.Background(), uuid.New(), jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		jobs.ReportStage(ctx, StageInstall)
		stop := watchInstall(ctx, dir, progressLock, "linux-64")
		<-step
		writeRecord(t, meta, "numpy-2.1.3-py312h58c1407_0.json")
		<-step
		for _, d := range []string{"six-1.17.0.dist-info", "ruamel_yaml-0.19.1.dist-info"} {
			if err := os.MkdirAll(filepath.Join(site, d), 0o755); err != nil {
				t.Error(err)
			}
		}
		<-step
		stop()
		jobs.ReportStage(ctx, "after")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	progress := func(want func(*jobs.Progress) bool) *jobs.Progress {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			j, err := runner.Get(job.ID)
			if err != nil {
				t.Fatal(err)
			}
			if want(j.Progress) {
				return j.Progress
			}
			if time.Now().After(deadline) {
				t.Fatalf("progress = %+v", j.Progress)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	first := progress(func(p *jobs.Progress) bool { return p != nil })
	if first.Done != 1 || first.Total != 4 || first.Package != nil {
		t.Errorf("before a package is put in place = %+v, want 1 of 4 and no package", first)
	}
	step <- struct{}{}
	p := progress(func(p *jobs.Progress) bool { return p != nil && p.Done == 2 })
	if pkg := p.Package; p.Total != 4 || pkg == nil || pkg.Name != "numpy" || pkg.Version != "2.1.3" || pkg.Kind != "conda" ||
		pkg.Channel != "https://conda.anaconda.org/conda-forge/" || pkg.Size == nil || *pkg.Size != 8388608 {
		t.Errorf("after numpy = %+v (package %+v)", p, p.Package)
	}
	step <- struct{}{}
	p = progress(func(p *jobs.Progress) bool { return p != nil && p.Done == 4 })
	if pkg := p.Package; p.Total != 4 || pkg == nil || pkg.Kind != "pypi" || pkg.Channel != "" || pkg.Size != nil ||
		(pkg.Name != "six" && pkg.Name != "ruamel-yaml") {
		t.Errorf("after the PyPI packages = %+v (package %+v)", p, p.Package)
	}
	step <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	end, err := runner.Wait(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if end.Progress != nil {
		t.Errorf("progress after the next stage = %+v, want none", end.Progress)
	}
}

// No progress for a platform the lock does not resolve, or none.
func TestLockedPackages(t *testing.T) {
	if got := lockedPackages(progressLock, "linux-64"); len(got) != 4 {
		t.Errorf("linux-64 = %v, want bzip2, numpy, six and ruamel-yaml", got)
	}
	for _, platform := range []string{"", "osx-arm64"} {
		if got := lockedPackages(progressLock, platform); got != nil {
			t.Errorf("platform %q = %v, want none", platform, got)
		}
	}
	if got := lockedPackages("not a lock", "linux-64"); got != nil {
		t.Errorf("a lock that does not read = %v", got)
	}
}

// A .dist-info directory and the lock name its package by the same key,
// whatever the case and separators; anything else in site-packages has
// none.
func TestDistInfoKey(t *testing.T) {
	for dir, lock := range map[string][2]string{
		"ruamel_yaml-0.19.1.dist-info":       {"ruamel-yaml", "0.19.1"},
		"typing_extensions-4.16.0.dist-info": {"typing-extensions", "4.16.0"},
		"PyYAML-6.0.5.dist-info":             {"pyyaml", "6.0.5"},
		"zope.interface-7.0rc1.dist-info":    {"zope-interface", "7.0RC1"},
	} {
		if got, want := distInfoKey(dir), pypiRecordKey(lock[0], lock[1]); got != want {
			t.Errorf("distInfoKey(%q) = %q, want %q", dir, got, want)
		}
	}
	for _, dir := range []string{"six", "six-1.17.0.egg-info", "-1.0.dist-info", "six.dist-info", "__pycache__"} {
		if got := distInfoKey(dir); got != "" {
			t.Errorf("distInfoKey(%q) = %q, want none", dir, got)
		}
	}
}
