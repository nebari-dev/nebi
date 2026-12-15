// Package core is the data and the rules of the team server, as
// https://github.com/nebari-dev/nebi/issues/737 specifies them: the models,
// the database and its migration, who a caller is (SignIn, LoadCaller,
// Anonymous), what role they have on a project (Authorize,
// VisibleProjects) and the audit log (writeAudit, AuditLog), and, as
// https://github.com/nebari-dev/nebi/issues/733 specifies them, a
// project's line of versions with the line rule (CreateProject,
// PushVersion, ListVersions, GetVersion), its tags (ListTags, SetTag,
// RemoveTag) and its publication records, and, as
// https://github.com/nebari-dev/nebi/issues/734 specifies them, the
// project list and the delete of a project (ListProjects, GetProject,
// DeleteProject), and, as https://github.com/nebari-dev/nebi/issues/742
// specifies it, access to a project (ListAccess, SetAccess, RemoveAccess,
// with the last-owner rule) and the search for a user or a group to give
// it to (SearchUsers, SearchGroups).
//
// Every function of core that reads or changes a project takes the Caller
// and checks the caller's role first; nowayaround_test.go enforces it for
// the exported ones. Every write writes its audit entry in the same
// transaction (see tx and writeAudit). Refusals are the errors in
// errors.go, for the HTTP layer to map with errors.Is.
//
// core imports gorm and internal/artifact. It does not import net/http, and
// it reads no environment variable and no configuration file: the
// composition root in internal/server passes in what it needs. See
// imports_test.go.
package core
