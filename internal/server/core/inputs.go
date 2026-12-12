package core

import "time"

// The checks on the values a client sends that the database or the JSON
// of a response could not hold as they are. Each one refuses the value
// before it reaches the database, the same way on both drivers.

// minCreationTime and maxCreationTime bound a creation time, in UTC: the
// times JSON writes (RFC 3339 has four-digit years) and both databases
// store and give back unchanged. A time outside them, such as
// 0000-01-01T00:00:00+01:00, which is year -1 in UTC, would be stored and
// then break every response that holds it.
var (
	minCreationTime = time.Date(0, time.January, 1, 0, 0, 0, 0, time.UTC)
	maxCreationTime = time.Date(9999, time.December, 31, 23, 59, 59, 999999000, time.UTC)
)

// inTimeRange says whether t, in UTC, is between minCreationTime and
// maxCreationTime.
func inTimeRange(t time.Time) bool {
	return !t.Before(minCreationTime) && !t.After(maxCreationTime)
}

// checkCreationTime refuses a creation time the server cannot store and
// give back unchanged, as an *InvalidFieldError for field: one outside
// minCreationTime and maxCreationTime, and the zero time, which is what a
// missing created_at decodes to and which the database would replace with
// the server's clock, so the version's ID would no longer match it. The
// rule on the creation time itself, at most MaxCreationTimeAhead after the
// server's clock, is checked after the files and the IDs (PushVersion).
func checkCreationTime(at time.Time, field string) error {
	if at.IsZero() {
		return invalidField(field, "a version needs a creation time")
	}
	if !inTimeRange(at) {
		return invalidField(field, "a creation time is from "+minCreationTime.Format(time.RFC3339Nano)+
			" to "+maxCreationTime.Format(time.RFC3339Nano)+" in UTC")
	}
	return nil
}
