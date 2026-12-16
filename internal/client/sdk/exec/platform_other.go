//go:build !darwin

package exec

// translated is false off macOS: only macOS runs an amd64 build on ARM in
// a way this package checks (see Platform).
func translated() bool { return false }
