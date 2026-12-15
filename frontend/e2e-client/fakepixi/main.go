// Command fakepixi stands in for pixi in the client app's end-to-end
// tests. It does what the nebi binary tests' stand-in does
// (cmd/nebi-cli/testdata/fakepixi): it solves nothing and installs nothing,
// and finishes at once. A test can also hold an install running, to see a
// job while it runs:
//
//   - pixi --version prints the version build.mjs builds it with.
//   - pixi lock writes a pixi.lock in the working directory. With
//     FAKEPIXI_WAIT_FOR set, it first waits until that file exists.
//   - pixi lock --check succeeds and does nothing.
//   - pixi install succeeds and does nothing, unless the working
//     directory (the project's) holds a file named .e2e-hold. Then it
//     writes a line of output every 200 ms until that file is removed,
//     and then succeeds; or it fails once a file named .e2e-fail is there.
//     A cancel stops it, as it stops pixi.
package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"time"
)

// version is set by build.mjs with -ldflags "-X main.version=...".
var version = "0.0.0"

const (
	holdFile = ".e2e-hold"
	failFile = ".e2e-fail"
)

func main() {
	args := os.Args[1:]
	switch {
	case slices.Equal(args, []string{"--version"}):
		fmt.Printf("pixi %s\n", version)
	case len(args) > 0 && args[0] == "lock" && slices.Contains(args, "--check"):
	case len(args) > 0 && args[0] == "lock":
		if wait := os.Getenv("FAKEPIXI_WAIT_FOR"); wait != "" {
			for !exists(wait) {
				time.Sleep(20 * time.Millisecond)
			}
		}
		if err := os.WriteFile("pixi.lock", []byte("version: 6\n"), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case len(args) > 0 && args[0] == "install":
		os.Exit(install())
	default:
		fmt.Fprintf(os.Stderr, "fakepixi: unexpected arguments %q\n", args)
		os.Exit(2)
	}
}

// install holds while the working directory has .e2e-hold, and returns
// the exit code.
func install() int {
	if !exists(holdFile) {
		return 0
	}
	packages := []string{"python", "numpy", "pandas", "scipy", "matplotlib"}
	fmt.Println(" INFO pixi_core::install: installing environment 'default'")
	for step := 0; exists(holdFile); step++ {
		if exists(failFile) {
			fmt.Fprintln(os.Stderr, "Error:   × failed to fetch "+packages[step%len(packages)])
			fmt.Fprintln(os.Stderr, "  ╰─> connection closed before message completed")
			return 1
		}
		fmt.Printf(" INFO rattler::install: downloading %s (step %d)\n", packages[step%len(packages)], step+1)
		time.Sleep(200 * time.Millisecond)
	}
	fmt.Println(" INFO rattler::install: linked every package into .pixi/envs/default")
	return 0
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil || !errors.Is(err, fs.ErrNotExist)
}
