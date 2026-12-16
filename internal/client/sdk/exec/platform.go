package exec

import "runtime"

// Platform returns this machine's pixi platform, such as osx-arm64 or
// linux-64, or "" for an operating system and architecture pixi has no
// platform for.
//
// It is read from the operating system and architecture nebi was built
// for, not from pixi info, so it needs no pixi and costs nothing: the CLI
// and nebi-web answer it with no pixi installed. A nebi built for amd64
// that macOS runs under Rosetta reports osx-arm64, the machine's own
// platform: the binary's would be osx-64. A nebi built for amd64 that
// Windows on ARM emulates reports win-64; Windows has no check as cheap.
func Platform() string {
	return platformOf(runtime.GOOS, runtime.GOARCH, translated())
}

// platformOf is the pixi platform of goos and goarch, with translated set
// when macOS runs an amd64 build under Rosetta on Apple silicon.
func platformOf(goos, goarch string, translated bool) string {
	if goos == "darwin" && goarch == "amd64" && translated {
		goarch = "arm64"
	}
	switch goos + "/" + goarch {
	case "darwin/arm64":
		return "osx-arm64"
	case "darwin/amd64":
		return "osx-64"
	case "linux/amd64":
		return "linux-64"
	case "linux/arm64":
		return "linux-aarch64"
	case "linux/386":
		return "linux-32"
	case "linux/ppc64le":
		return "linux-ppc64le"
	case "linux/s390x":
		return "linux-s390x"
	case "linux/riscv64":
		return "linux-riscv64"
	case "windows/amd64":
		return "win-64"
	case "windows/arm64":
		return "win-arm64"
	case "windows/386":
		return "win-32"
	}
	return ""
}
