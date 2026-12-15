package apiconv

import (
	"regexp"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// shortJobIDLength is how much of a job ID a log's file name keeps: the
// first group of the UUID.
const shortJobIDLength = 8

var unsafeFileNameChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// JobLogName returns the file name of a job's log, as GET /jobs/{id}/logs
// names it in Content-Disposition and POST /desktop/save-file offers it:
// "<project>-<type>-<short job ID>.log". projectName is "" when the project
// is gone, and the name then starts with "job". Any character other than
// letters, digits, '.', '_' and '-' is replaced by '-', as in a version's
// archive name, so the name is safe in a header and on disk.
func JobLogName(j jobs.Job, projectName string) string {
	prefix := unsafeFileNameChars.ReplaceAllString(projectName, "-")
	if prefix == "" {
		prefix = "job"
	}
	short := j.ID.String()[:shortJobIDLength]
	return prefix + "-" + unsafeFileNameChars.ReplaceAllString(string(j.Type), "-") + "-" + short + ".log"
}
