// Command gendocs writes the CLI reference page,
// docs/src/content/docs/cli-reference.md, from the nebi command tree with
// github.com/spf13/cobra/doc (https://github.com/nebari-dev/nebi/issues/743,
// assumption 23). make docs-cli runs it from the repository root; it is not
// part of any release.
//
// The page is the same on every machine: it holds no date, no version and
// no path of the machine that wrote it, and the commands come in cobra's
// order, sorted by name.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"

	"github.com/nebari-dev/nebi/internal/client/cli"
)

// referencePath is the page, relative to the repository root.
const referencePath = "docs/src/content/docs/cli-reference.md"

// header is the page's Starlight front matter and its introduction. The
// table of contents lists the commands only, not the sections of each.
const header = `---
title: "CLI Reference"
description: "Every command and flag of the nebi CLI."
tableOfContents:
  maxHeadingLevel: 2
---

<!-- make docs-cli writes this page from the help texts in internal/client/cli: do not edit it by hand. -->

Nebi's CLI is ` + "`nebi`" + `. This page is generated from the commands' help texts: ` + "`nebi <command> --help`" + ` prints the same text for one command.

The CLI, ` + "`nebi-web`" + ` and the desktop app share one data directory, and with it one list of projects, registries and server connection. While the app runs, a ` + "`nebi`" + ` command sends its work to the app; when it does not, the command does the work itself.

Wherever a command takes a version, it accepts ` + "`latest`" + `, a tag, a full version ID or a unique prefix of one. Commands that take an optional ` + "`[project]`" + ` use the project whose directory holds the current directory when it is left out.

`

func main() {
	out := flag.String("o", referencePath, "file to write the page to")
	flag.Parse()

	page, err := reference()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gendocs: %v\n", err)
		os.Exit(1)
	}

	if err := os.WriteFile(*out, page, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "gendocs: %v\n", err)
		os.Exit(1)
	}
}

// reference returns the page for a new nebi command tree.
func reference() ([]byte, error) {
	root := cli.RootCommand()

	// What cobra adds when the command runs, so the page shows every command
	// and flag of the built nebi: the help and completion commands and the
	// --version flag. doc adds --help to each command.
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	root.InitDefaultVersionFlag()

	var buf bytes.Buffer
	buf.WriteString(header)

	if err := writeCommand(&buf, root); err != nil {
		return nil, err
	}

	// One newline at the end of the file, as an editor leaves it.
	return append(bytes.TrimRight(buf.Bytes(), "\n"), '\n'), nil
}

// writeCommand writes cmd's section, then those of its subcommands, depth
// first. Hidden and deprecated commands are left out, as in nebi's help;
// the help command is in, as nebi --help lists it, although doc leaves it
// out of the links under SEE ALSO.
func writeCommand(buf *bytes.Buffer, cmd *cobra.Command) error {
	cmd.DisableAutoGenTag = true

	// A Long text is laid out for a terminal: aligned columns, <name>
	// placeholders and its own Usage and Examples sections. A code block
	// keeps it as nebi --help prints it.
	if cmd.Long != "" {
		cmd.Long = "```text\n" + strings.TrimRight(cmd.Long, "\n") + "\n```"
	}

	if err := doc.GenMarkdownCustom(cmd, buf, anchor); err != nil {
		return fmt.Errorf("%s: %w", cmd.CommandPath(), err)
	}

	for _, child := range cmd.Commands() {
		listed := child.IsAvailableCommand() || (!cmd.HasParent() && child.Name() == "help" && !child.Hidden)
		if !listed || child.IsAdditionalHelpTopicCommand() {
			continue
		}

		if err := writeCommand(buf, child); err != nil {
			return err
		}
	}

	return nil
}

// anchor turns the file name doc links a command to, such as
// "nebi_project_create.md", into the anchor of its heading on this page,
// "#nebi-project-create".
func anchor(file string) string {
	return "#" + strings.ReplaceAll(strings.TrimSuffix(file, ".md"), "_", "-")
}
