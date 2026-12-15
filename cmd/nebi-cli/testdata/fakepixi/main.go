// Command fakepixi stands in for pixi in the tests of the built nebi
// binary, as fakePixi does for the command tests in internal/client/cli:
// it solves nothing and installs nothing.
//
//   - pixi --version prints the version the test builds it with.
//   - pixi lock writes a pixi.lock in the working directory. With
//     FAKEPIXI_WAIT_FOR set, it first waits until that file exists.
//   - pixi lock --check and pixi install succeed and do nothing.
package main

import (
	"fmt"
	"os"
	"slices"
	"time"
)

// version is set by the test with -ldflags "-X main.version=...".
var version = "0.0.0"

func main() {
	args := os.Args[1:]
	switch {
	case slices.Equal(args, []string{"--version"}):
		fmt.Printf("pixi %s\n", version)
	case len(args) > 0 && args[0] == "lock" && slices.Contains(args, "--check"):
	case len(args) > 0 && args[0] == "lock":
		if wait := os.Getenv("FAKEPIXI_WAIT_FOR"); wait != "" {
			for {
				if _, err := os.Stat(wait); err == nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		if err := os.WriteFile("pixi.lock", []byte("version: 6\n"), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case len(args) > 0 && args[0] == "install":
	default:
		fmt.Fprintf(os.Stderr, "fakepixi: unexpected arguments %q\n", args)
		os.Exit(2)
	}
}
