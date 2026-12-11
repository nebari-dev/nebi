// Package core is the data and the rules of the team server: the models,
// the database and its migration, and (from later parts of
// https://github.com/nebari-dev/nebi/issues/737) who a caller is, what role
// they have and the audit log.
//
// core imports gorm and internal/artifact. It does not import net/http, and
// it reads no environment variable and no configuration file: the
// composition root in internal/server passes in what it needs. See
// imports_test.go.
package core
