package apiconv

import (
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// A job's progress goes out while it runs, and not once it ended; its
// name and install go out as the job carries them.
func TestJobProgressNameAndInstall(t *testing.T) {
	size := int64(7900000)
	j := jobs.Job{
		ID: uuid.New(), ProjectID: uuid.New(), ProjectName: "data-science", Install: true,
		Type: jobs.TypeCreate, Status: jobs.StatusRunning, Stage: "install",
		Progress: &jobs.Progress{Done: 12, Total: 26, Package: &jobs.ProgressPackage{
			Name: "numpy", Version: "2.1.3", Kind: "conda", Channel: "https://conda.anaconda.org/conda-forge/", Size: &size,
		}},
	}
	out := Job(j)
	if out.ProjectName != "data-science" || !out.Install {
		t.Errorf("job = %+v", out)
	}
	p := out.Progress
	if p == nil || p.Done != 12 || p.Total != 26 || p.Package == nil || p.Package.Name != "numpy" ||
		p.Package.Version != "2.1.3" || p.Package.Kind != "conda" || p.Package.Size == nil || *p.Package.Size != size {
		t.Errorf("progress = %+v", p)
	}

	j.Status = jobs.StatusCompleted
	if out := Job(j); out.Progress != nil {
		t.Errorf("progress of an ended job = %+v", out.Progress)
	}
}
