package boot

import "github.com/nebari-dev/nebi/internal/client/setup"

// The directories and pixi are found by internal/client/setup, which the
// CLI uses too. These names stay here so the entry points of nebi-web and
// the desktop app call boot alone.

// DataDir returns the data directory; see setup.DataDir.
func DataDir() (string, error) { return setup.DataDir() }

// ProjectsDir returns NEBI_PROJECTS_DIR; see setup.ProjectsDir.
func ProjectsDir() string { return setup.ProjectsDir() }

// FindPixi returns the pixi binary to use, or setup.ErrPixiNotFound; see
// setup.FindPixi.
func FindPixi() (string, error) { return setup.FindPixi() }
