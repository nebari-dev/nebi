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
// it) with two conda packages and a PyPI one for linux-64.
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
`

func writeRecord(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// An install reports the conda packages of the lock whose conda-meta
// record is in the environment, a record from an earlier install
// included, and names the one that appeared last; a record the lock does
// not hold and the PyPI package are not counted. The progress is cleared
// with the next stage.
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

	runner := jobs.NewMemory(jobs.Options{})
	t.Cleanup(runner.Close)
	step := make(chan struct{})
	job, err := runner.Submit(context.Background(), uuid.New(), jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		jobs.ReportStage(ctx, StageInstall)
		stop := watchInstall(ctx, dir, progressLock, "linux-64")
		<-step
		writeRecord(t, meta, "numpy-2.1.3-py312h58c1407_0.json")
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
	if first.Done != 1 || first.Total != 2 || first.Package != nil {
		t.Errorf("before a package is put in place = %+v, want 1 of 2 and no package", first)
	}
	step <- struct{}{}
	p := progress(func(p *jobs.Progress) bool { return p != nil && p.Done == 2 })
	if pkg := p.Package; p.Total != 2 || pkg == nil || pkg.Name != "numpy" || pkg.Version != "2.1.3" ||
		pkg.Channel != "https://conda.anaconda.org/conda-forge/" || pkg.Size == nil || *pkg.Size != 8388608 {
		t.Errorf("after numpy = %+v (package %+v)", p, p.Package)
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
func TestLockedCondaPackages(t *testing.T) {
	if got := lockedCondaPackages(progressLock, "linux-64"); len(got) != 2 {
		t.Errorf("linux-64 = %v, want bzip2 and numpy", got)
	}
	for _, platform := range []string{"", "osx-arm64"} {
		if got := lockedCondaPackages(progressLock, platform); got != nil {
			t.Errorf("platform %q = %v, want none", platform, got)
		}
	}
	if got := lockedCondaPackages("not a lock", "linux-64"); got != nil {
		t.Errorf("a lock that does not read = %v", got)
	}
}
