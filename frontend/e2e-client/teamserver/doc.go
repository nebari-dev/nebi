// Package teamserver holds the team server of the client app's end-to-end
// tests: TestTeamServer, in teamserver_test.go, starts a real nebi team
// server in-process with internal/server/servertest (auth.type dummy, on
// a new SQLite database) and serves it until it is stopped. The tests'
// global setup (frontend/e2e-client/global-setup.ts) builds it with
//
//	go test -c -tags e2e -o frontend/.e2e/teamserver ./frontend/e2e-client/teamserver
//
// and runs the binary with NEBI_E2E_TEAMSERVER_URL_FILE set. It is test
// code only: nothing ships it.
package teamserver
