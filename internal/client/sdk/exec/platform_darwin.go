package exec

import "golang.org/x/sys/unix"

// translated reports whether macOS runs this process under Rosetta: the
// sysctl is 1 then, 0 for a native process, and missing on a Mac that has
// no Rosetta.
func translated() bool {
	v, err := unix.SysctlUint32("sysctl.proc_translated")
	return err == nil && v == 1
}
