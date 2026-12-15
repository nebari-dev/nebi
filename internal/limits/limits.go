package limits

// Limits captures the size caps on the files of a bundle read from or
// written to a registry.
type Limits struct {
	ManifestBytes int
	LockBytes     int
}

// ProcessLimits captures OS-level limits for child processes.
type ProcessLimits struct {
	CPUSeconds int
	FileBytes  int64
}

// Defaults returns the size caps on a bundle's files.
func Defaults() Limits {
	return Limits{
		ManifestBytes: 1 * 1024 * 1024,
		LockBytes:     16 * 1024 * 1024,
	}
}
