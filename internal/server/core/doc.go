// Package core is the data and the rules of the team server, as
// https://github.com/nebari-dev/nebi/issues/737 specifies them: the models,
// the database and its migration, who a caller is (SignIn, LoadCaller,
// Anonymous) and the audit log (writeAudit), and (from later parts) what
// role they have on a project.
//
// Every write writes its audit entry in the same transaction (see tx and
// writeAudit). Refusals are the errors in errors.go, for the HTTP layer to
// map with errors.Is.
//
// core imports gorm and internal/artifact. It does not import net/http, and
// it reads no environment variable and no configuration file: the
// composition root in internal/server passes in what it needs. See
// imports_test.go.
package core
