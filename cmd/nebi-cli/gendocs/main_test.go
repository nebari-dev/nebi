package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/nebari-dev/nebi/internal/client/cli"
)

// TestReferenceIsCurrent fails when the committed CLI reference is not what
// make docs-cli writes, so go test catches a command, a flag or a help text
// that changed without the page (https://github.com/nebari-dev/nebi/issues/743,
// assumption 23). CI checks the same with make docs-cli and git diff.
func TestReferenceIsCurrent(t *testing.T) {
	want, err := reference()
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(referencePath)))
	if err != nil {
		t.Fatal(err)
	}

	if bytes.Equal(got, want) {
		return
	}

	gotLines := strings.Split(string(got), "\n")
	wantLines := strings.Split(string(want), "\n")
	for i := 0; i < len(gotLines) || i < len(wantLines); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Fatalf("%s is stale: run make docs-cli\nline %d is\n\t%q\nand should be\n\t%q", referencePath, i+1, g, w)
		}
	}
}

// TestReferenceCoversEveryCommandAndFlag walks a command tree of its own
// and checks that the page has a section for every command nebi --help
// lists, and that each section names every flag the command takes.
func TestReferenceCoversEveryCommandAndFlag(t *testing.T) {
	page, err := reference()
	if err != nil {
		t.Fatal(err)
	}

	sections := map[string]string{}
	for _, part := range strings.Split("\n"+string(page), "\n## ")[1:] {
		path, body, _ := strings.Cut(part, "\n")
		sections[path] = body
	}

	root := cli.RootCommand()
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	root.InitDefaultVersionFlag()

	commands := 0
	var visit func(cmd *cobra.Command)
	visit = func(cmd *cobra.Command) {
		commands++
		cmd.InitDefaultHelpFlag()

		body, ok := sections[cmd.CommandPath()]
		if !ok {
			t.Errorf("no section for %q", cmd.CommandPath())
			return
		}

		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			if !f.Hidden && !strings.Contains(body, "--"+f.Name+" ") {
				t.Errorf("section %q does not name --%s", cmd.CommandPath(), f.Name)
			}
		})

		for _, child := range cmd.Commands() {
			if child.Hidden || child.Deprecated != "" {
				continue
			}
			visit(child)
		}
	}
	visit(root)

	if commands != len(sections) {
		t.Errorf("the tree has %d commands and the page %d sections", commands, len(sections))
	}
}

// TestReferenceSameOnEveryMachine checks that nothing of the machine that
// runs make docs-cli ends up in the page: a home directory, a data
// directory, a projects directory or a user name.
func TestReferenceSameOnEveryMachine(t *testing.T) {
	first, err := reference()
	if err != nil {
		t.Fatal(err)
	}

	other := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE", "XDG_DATA_HOME", "APPDATA", "NEBI_DATA_DIR", "NEBI_PROJECTS_DIR"} {
		t.Setenv(name, filepath.Join(other, name))
	}
	t.Setenv("USER", "someone-else")
	t.Setenv("USERNAME", "someone-else")

	second, err := reference()
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(first, second) {
		t.Error("the page depends on the environment it is generated in")
	}

	if strings.Contains(string(second), other) {
		t.Errorf("the page holds the path %s", other)
	}
}
