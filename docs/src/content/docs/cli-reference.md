---
title: "CLI Reference"
description: "Every command and flag of the nebi CLI."
tableOfContents:
  maxHeadingLevel: 2
---

<!-- make docs-cli writes this page from the help texts in internal/client/cli: do not edit it by hand. -->

Nebi's CLI is `nebi`. This page is generated from the commands' help texts: `nebi <command> --help` prints the same text for one command.

The CLI, `nebi-web` and the desktop app share one data directory, and with it one list of projects, registries and server connection. While the app runs, a `nebi` command sends its work to the app; when it does not, the command does the work itself.

Wherever a command takes a version, it accepts `latest`, a tag, a full version ID or a unique prefix of one. Commands that take an optional `[project]` use the project whose directory holds the current directory when it is left out.

## nebi

Nebi - project management for Pixi

### Synopsis

```text
Nebi manages projects backed by Pixi workspaces.

Environment variables:
  NEBI_DATA_DIR      Override the data directory
  NEBI_PROJECTS_DIR  Directory for new projects when no path is given (default: ~/nebi-projects)
  NEBI_PIXI_PATH     Path to the pixi binary to use
  NEBI_SECRETS_KEY   Keep registry passwords and server tokens in a file in the data directory,
                     encrypted with this key of at least 32 characters, instead of the OS keyring
```

### Options

```
  -h, --help      help for nebi
  -v, --version   version for nebi
```

### SEE ALSO

* [nebi completion](#nebi-completion)	 - Generate the autocompletion script for the specified shell
* [nebi import](#nebi-import)	 - Import a project from an OCI registry or from the connected server
* [nebi job](#nebi-job)	 - List, show, follow and cancel background jobs
* [nebi project](#nebi-project)	 - Manage projects
* [nebi publish](#nebi-publish)	 - Publish a version of a project to OCI registries
* [nebi pull](#nebi-pull)	 - Pull a project's versions from the server
* [nebi push](#nebi-push)	 - Push a project's versions to the server
* [nebi rebase](#nebi-rebase)	 - Record the unpushed versions again on top of the server's
* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from
* [nebi server](#nebi-server)	 - Connect this machine to a nebi server
* [nebi status](#nebi-status)	 - Show where a project is relative to the server
* [nebi unpublish](#nebi-unpublish)	 - Delete a published version from a registry
* [nebi version](#nebi-version)	 - Print the version

## nebi completion

Generate the autocompletion script for the specified shell

### Synopsis

```text
Generate the autocompletion script for nebi for the specified shell.
See each sub-command's help for details on how to use the generated script.
```

### Options

```
  -h, --help   help for completion
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi
* [nebi completion bash](#nebi-completion-bash)	 - Generate the autocompletion script for bash
* [nebi completion fish](#nebi-completion-fish)	 - Generate the autocompletion script for fish
* [nebi completion powershell](#nebi-completion-powershell)	 - Generate the autocompletion script for powershell
* [nebi completion zsh](#nebi-completion-zsh)	 - Generate the autocompletion script for zsh

## nebi completion bash

Generate the autocompletion script for bash

### Synopsis

```text
Generate the autocompletion script for the bash shell.

This script depends on the 'bash-completion' package.
If it is not installed already, you can install it via your OS's package manager.

To load completions in your current shell session:

	source <(nebi completion bash)

To load completions for every new session, execute once:

#### Linux:

	nebi completion bash > /etc/bash_completion.d/nebi

#### macOS:

	nebi completion bash > $(brew --prefix)/etc/bash_completion.d/nebi

You will need to start a new shell for this setup to take effect.
```

```
nebi completion bash
```

### Options

```
  -h, --help              help for bash
      --no-descriptions   disable completion descriptions
```

### SEE ALSO

* [nebi completion](#nebi-completion)	 - Generate the autocompletion script for the specified shell

## nebi completion fish

Generate the autocompletion script for fish

### Synopsis

```text
Generate the autocompletion script for the fish shell.

To load completions in your current shell session:

	nebi completion fish | source

To load completions for every new session, execute once:

	nebi completion fish > ~/.config/fish/completions/nebi.fish

You will need to start a new shell for this setup to take effect.
```

```
nebi completion fish [flags]
```

### Options

```
  -h, --help              help for fish
      --no-descriptions   disable completion descriptions
```

### SEE ALSO

* [nebi completion](#nebi-completion)	 - Generate the autocompletion script for the specified shell

## nebi completion powershell

Generate the autocompletion script for powershell

### Synopsis

```text
Generate the autocompletion script for powershell.

To load completions in your current shell session:

	nebi completion powershell | Out-String | Invoke-Expression

To load completions for every new session, add the output of the above command
to your powershell profile.
```

```
nebi completion powershell [flags]
```

### Options

```
  -h, --help              help for powershell
      --no-descriptions   disable completion descriptions
```

### SEE ALSO

* [nebi completion](#nebi-completion)	 - Generate the autocompletion script for the specified shell

## nebi completion zsh

Generate the autocompletion script for zsh

### Synopsis

```text
Generate the autocompletion script for the zsh shell.

If shell completion is not already enabled in your environment you will need
to enable it.  You can execute the following once:

	echo "autoload -U compinit; compinit" >> ~/.zshrc

To load completions in your current shell session:

	source <(nebi completion zsh)

To load completions for every new session, execute once:

#### Linux:

	nebi completion zsh > "${fpath[1]}/_nebi"

#### macOS:

	nebi completion zsh > $(brew --prefix)/share/zsh/site-functions/_nebi

You will need to start a new shell for this setup to take effect.
```

```
nebi completion zsh [flags]
```

### Options

```
  -h, --help              help for zsh
      --no-descriptions   disable completion descriptions
```

### SEE ALSO

* [nebi completion](#nebi-completion)	 - Generate the autocompletion script for the specified shell

## nebi help

Help about any command

### Synopsis

```text
Help provides help for any command in the application.
Simply type nebi help [path to command] for full details.
```

```
nebi help [command] [flags]
```

### Options

```
  -h, --help   help for help
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi import

Import a project from an OCI registry or from the connected server

### Synopsis

```text
Import a bundle from an OCI registry, or a project from the connected nebi
server, as a new project, tracked like any other.

From a registry, the project's first version is the bundle's pixi.toml and
pixi.lock, byte for byte, and it can be installed, versioned and published.

The reference is host/repository:tag or host/repository@sha256:<digest>. The
saved registry that matches its host supplies the credentials, or the bundle
is read anonymously when none does. --registry names the registry to use
instead; the reference may then leave out the host, and is read in that
registry, under its namespace.

--name is the project name, and is required: the name in the bundle's
pixi.toml is not used, and is not rewritten either. The project directory is
set with --path, as for 'nebi project create'. A directory that already holds
a pixi.toml or a pixi.lock is refused.

The bundle is read first, so a wrong reference, refused credentials or an
artifact that is not a nebi bundle is reported before a project is created.
The command then waits for the import, and prints where the project is. A
failed import leaves no project behind.

With --from-server, <project> is a project on the connected server, named by
its name or its ID. Every version of the server project is recorded, with its
tags and publication records, and the project is linked to it, so it can be
pushed to and pulled from. The latest version, or the one --version names (a
version ID, a unique prefix of one, or a server tag), is written to the project
directory. --name is the local project name, by default the server project's
name. The same server project can be imported any number of times, under
different names. The server project is read first, so one that does not exist
or is not shared with you is reported before a project is created.
--from-server and a registry reference, or --registry, do not go together.

Usage:
  nebi import <reference> --name <name> [--path <dir>] [--registry <name>] [--install]
  nebi import --from-server <project> [--name <name>] [--path <dir>] [--version <ref>] [--install]

Examples:
  nebi import ghcr.io/nebari-dev/my-env:a3f9c1b --name my-env                 # Import by tag
  nebi import ghcr.io/nebari-dev/my-env@sha256:<digest> --name my-env         # Import by digest
  nebi import my-env:a3f9c1b --registry ghcr --name my-env                     # Read in the registry called ghcr
  nebi import ghcr.io/nebari-dev/my-env:a3f9c1b --name my-env --path ./my-env --install
  nebi import --from-server data-science                                       # Import a server project
  nebi import --from-server data-science --name ds-old --version stable --install
```

```
nebi import (<reference> | --from-server <project>) [flags]
```

### Options

```
      --from-server string   Import this project of the connected server, named by its name or its ID, instead of a registry reference
  -h, --help                 help for import
      --install              Also run pixi install once the version is recorded
      --name string          Name of the new project (required for a registry reference; default with --from-server: the server project's name)
      --path string          Project directory, relative to the current directory unless absolute; may be an existing directory that has no pixi.toml or pixi.lock (default: ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set)
      --registry string      Name of the saved registry whose credentials read the bundle; the reference may then leave out the host
      --version string       With --from-server: the version to write to the project directory, a version ID, a unique prefix of one, or a server tag (default: the server's latest)
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi job

List, show, follow and cancel background jobs

### Synopsis

```text
List, show, follow and cancel the background jobs that create, install,
uninstall, publish and import projects, and remove the files of deleted ones.

How long a job is kept:
  A job is kept in the memory of the process that runs it, never on disk.

  While the nebi app (the desktop app or nebi-web) is running, it runs every
  job, also the jobs of nebi commands, which send their work to it. These
  commands show the app's jobs. The app keeps every pending and running job,
  the latest finished job of each type for each project, and the 200 most
  recently finished others. When the app exits, it cancels its pending and
  running jobs, except a file removal that has started, which it finishes
  first, and all of its jobs are gone. Ctrl-C in a nebi command that waits
  for a job in the app leaves the job running there.

  With no nebi app running, a nebi command runs its job itself, waits for it
  and exits when it is done; Ctrl-C cancels it. The job is gone with the
  command: 'nebi job list' then lists nothing, and 'nebi job show', 'logs'
  and 'cancel' find no job.
```

### Options

```
  -h, --help   help for job
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi
* [nebi job cancel](#nebi-job-cancel)	 - Cancel a job
* [nebi job list](#nebi-job-list)	 - List jobs, newest first
* [nebi job logs](#nebi-job-logs)	 - Print a job's output
* [nebi job show](#nebi-job-show)	 - Show a job's status, stage, error and times

## nebi job cancel

Cancel a job

### Synopsis

```text
Cancel a job and print its status after the call.

A pending job is cancelled at once. A running job is told to stop, and may
still be running when the command returns: it ends as cancelled once its work
has stopped. Cancelling a job that has finished changes nothing. A job that
removes the files of a deleted project cannot be cancelled, since stopping it
part way would leave some of the files.

Usage:
  nebi job cancel <id>

Examples:
  nebi job cancel 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21    # Cancel the job
```

```
nebi job cancel <id> [flags]
```

### Options

```
  -h, --help   help for cancel
```

### SEE ALSO

* [nebi job](#nebi-job)	 - List, show, follow and cancel background jobs

## nebi job list

List jobs, newest first

### Synopsis

```text
List every job the nebi app keeps, newest first, or oldest first with
--sort oldest. With no nebi app running there are none, and nothing is
printed (see 'nebi job --help').

--status and --type can be repeated, or given several values separated by
commas: a job matches when it has any of them. --project takes a project
name. The filters combine.

Statuses: pending, running, completed, failed, cancelled
Types:    create, create_version, install, uninstall, delete_files, publish, unpublish, registry_import, server_import, push, pull, rebase, reset_to_server
Sorts:    newest, oldest

Usage:
  nebi job list [--status <status>]... [--type <type>]... [--project <name>] [--sort <sort>] [--json]

Examples:
  nebi job list                                        # List the jobs
  nebi job list --status pending --status running      # List the jobs that have not finished
  nebi job list --type install --project myproject     # List the install jobs of myproject
  nebi job list --sort oldest                          # List the jobs, oldest first
  nebi job list --json                                 # List the jobs in JSON format
```

```
nebi job list [flags]
```

### Options

```
  -h, --help             help for list
      --json             Output as JSON
      --project string   Only the jobs of the project with this name
      --sort string      The order: newest or oldest first (default "newest")
      --status strings   Only jobs with this status (may be repeated)
      --type strings     Only jobs of this type (may be repeated)
```

### SEE ALSO

* [nebi job](#nebi-job)	 - List, show, follow and cancel background jobs

## nebi job logs

Print a job's output

### Synopsis

```text
Print the output a job has kept: the last 1 MiB it wrote.

With --follow, the command prints the kept output and then the new output as
the job writes it, until the job finishes. It exits 0 when the job
completed, and 1 when it failed or was cancelled. Ctrl-C stops following and
leaves the job running.

Usage:
  nebi job logs <id> [--follow]

Examples:
  nebi job logs 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21             # Print the job's output
  nebi job logs 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21 --follow    # Follow the job until it finishes
```

```
nebi job logs <id> [flags]
```

### Options

```
  -f, --follow   Print new output as the job writes it, until it finishes
  -h, --help     help for logs
```

### SEE ALSO

* [nebi job](#nebi-job)	 - List, show, follow and cancel background jobs

## nebi job show

Show a job's status, stage, error and times

### Synopsis

```text
Show a job: its type, project, status, the last stage it reported, why it
failed, when it was created, started and finished, and how long it ran.

Usage:
  nebi job show <id> [--json]

Examples:
  nebi job show 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21           # Show the job
  nebi job show 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21 --json    # Show the job in JSON format
```

```
nebi job show <id> [flags]
```

### Options

```
  -h, --help   help for show
      --json   Output as JSON
```

### SEE ALSO

* [nebi job](#nebi-job)	 - List, show, follow and cancel background jobs

## nebi project

Manage projects

### Options

```
  -h, --help   help for project
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi
* [nebi project create](#nebi-project-create)	 - Create a new project
* [nebi project delete](#nebi-project-delete)	 - Delete a project
* [nebi project install](#nebi-project-install)	 - Install a version of a project
* [nebi project list](#nebi-project-list)	 - List tracked projects
* [nebi project publications](#nebi-project-publications)	 - List where a project's versions are published
* [nebi project rename](#nebi-project-rename)	 - Rename a project
* [nebi project show](#nebi-project-show)	 - Show the details of a project
* [nebi project tags](#nebi-project-tags)	 - List the tags of a project
* [nebi project uninstall](#nebi-project-uninstall)	 - Remove a project's environment
* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project create

Create a new project

### Synopsis

```text
Create a new project and register it for tracking.

The manifest is supplied in one of two ways, which cannot be combined:
  --platform, --channel, --package   Build a new pixi.toml from flags. At least
                                     one --platform and one --channel are required.
  --from-file <pixi.toml>            Copy an existing pixi.toml file. It must declare
                                     at least one platform. Its [workspace].name is
                                     set to <name>.

--description is required: it describes the project's first version, which
the version list and the app name it by.

--adopt <directory> makes a project of a directory that already is a pixi
project, in place: its pixi.toml and pixi.lock are recorded as they are as the
first version, after a check that pixi.lock matches pixi.toml. Nothing in the
directory is changed and nothing is solved. A directory with no pixi.toml or no
pixi.lock, a lock that does not match, and a directory that is, is inside or
contains a project are refused. The manifest and the directory come from
--adopt, so it cannot be combined with --path, --from-file, --platform,
--channel or --package; --tag and --install apply. After adopting, nebi owns
the directory: 'nebi project delete --delete-files' removes it with
everything in it, your own files included.

The project directory is set with --path. When --path is omitted, the directory
is ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set. The
manifest is written to pixi.toml in that directory, which must not already
contain a pixi.toml.

Usage:
  nebi project create <name> --description <text> [--path <dir>] [--platform <platform>]...
                             [--channel <channel>]... [--package <spec>]... [--from-file <pixi.toml>]
                             [--tag <tag>]... [--install]
  nebi project create <name> --description <text> --adopt <dir> [--tag <tag>]... [--install]

Examples:
  nebi project create myproject -d "First version" --platform linux-64 --channel conda-forge    # Create a project from flags
  nebi project create myproject -d "First version" --from-file ./pixi.toml                      # Create a project from a pixi.toml file
  nebi project create myproject -d "First version" --from-file ./pixi.toml --path ./myproject   # Create a project in the given directory
  nebi project create myproject -d "First version" --adopt ./my-pixi-project                    # Adopt an existing pixi project in place
```

```
nebi project create <name> [flags]
```

### Options

```
      --adopt string          Existing pixi project directory to adopt in place: its pixi.toml and pixi.lock become the first version. 'nebi project delete --delete-files' then removes it with all its contents
      --channel strings       Conda channel (may be repeated)
  -d, --description string    Description of the project's first version (required)
      --from-file string      Path to a pixi.toml file to use as the manifest; cannot be combined with --platform, --channel or --package
  -h, --help                  help for create
      --install               Also run pixi install after pixi lock
      --package stringArray   Package specification, one package per flag (may be repeated)
      --path string           Project directory, relative to the current directory unless absolute; may be an existing directory that has no pixi.toml. 'nebi project delete --delete-files' removes it with all its contents (default: ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set)
      --platform strings      Target platform (may be repeated)
      --tag strings           Tag for the project's first version (may be repeated)
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project delete

Delete a project

### Synopsis

```text
Delete a tracked project.

Without --delete-files, nebi's records of the project are removed. The files
in the project directory are left in place, and the directory path is printed.

With --delete-files, the whole project directory is also removed, including
files nebi did not write, whether nebi created the directory or the project
was created in an existing one. Before anything is removed, the directory is
printed with a warning that everything in it will be removed, and
confirmation is requested. --force skips the confirmation. When the input is
not a terminal, the command refuses unless --force is given.

A project whose versions were pushed to a server is not deleted from the server.

Usage:
  nebi project delete <name> [--delete-files] [--force]

Examples:
  nebi project delete myproject                           # Delete the project and leave its files in place
  nebi project delete myproject --delete-files            # Also remove the project directory, after confirmation
  nebi project delete myproject --delete-files --force    # Remove the project directory without confirmation
```

```
nebi project delete <name> [flags]
```

### Options

```
      --delete-files   Also remove the whole project directory, including files nebi did not write
  -f, --force          Skip the confirmation prompt
  -h, --help           help for delete
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project install

Install a version of a project

### Synopsis

```text
Install a version of a project into its directory: the version's pixi.toml
and pixi.lock are written there and pixi install runs. One version is
installed at a time: installing another replaces it, and installing the
installed version again repairs its environment.

--version names the version: latest, a tag, a full version ID or a unique
prefix of one. Without it, the version installed last is installed; when none
was, the version whose install did not finish, or else the latest version.

The install overwrites pixi.toml and pixi.lock, so it is refused when they hold
changes that are in no version. --force overwrites them; 'nebi project version
create' records them as a version first. The install checks the files again
when it starts, so an edit made while it waited makes it fail and change
nothing.

The command waits for the install and prints its output. When the install
fails or is cancelled, it prints why after the output and exits non-zero.

Usage:
  nebi project install <project> [--version <version>] [--force]

Examples:
  nebi project install myproject                    # Install the version installed last, or the latest
  nebi project install myproject --version v1       # Install the version tagged v1
  nebi project install myproject --version 9f2c1e7  # Install the version whose ID starts with 9f2c1e7
  nebi project install myproject --force            # Install and overwrite changes in pixi.toml and pixi.lock
```

```
nebi project install <project> [flags]
```

### Options

```
  -f, --force            Overwrite changes in pixi.toml and pixi.lock that are in no version
  -h, --help             help for install
      --version string   Version to install: latest, a tag, a full version ID or a unique prefix of one (default: the version installed last, else one whose install did not finish, else the latest)
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project list

List tracked projects

### Synopsis

```text
List all projects tracked by nebi.

Usage:
  nebi project list [--json]

Examples:
  nebi project list           # List projects
  nebi project list --json    # List projects in JSON format
```

```
nebi project list [flags]
```

### Options

```
  -h, --help   help for list
      --json   Output as JSON
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project publications

List where a project's versions are published

### Synopsis

```text
List the publications of every version of a project: the version's short ID,
the reference it was published under, the status and the digest. A failed
publication shows the code of its error. Without a project, the project whose
directory holds the current directory is listed.

Usage:
  nebi project publications [project] [--json]

Examples:
  nebi project publications myproject           # List publications
  nebi project publications myproject --json    # List publications in JSON format
```

```
nebi project publications [project] [flags]
```

### Options

```
  -h, --help   help for publications
      --json   Output as JSON
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project rename

Rename a project

### Synopsis

```text
Rename a tracked project. The new name is validated against the same rules
that apply to 'nebi project create'. The project directory and the name in
pixi.toml are not changed.

Usage:
  nebi project rename <name> <new-name>

Examples:
  nebi project rename myproject newname    # Rename myproject to newname
```

```
nebi project rename <name> <new-name> [flags]
```

### Options

```
  -h, --help   help for rename
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project show

Show the details of a project

### Synopsis

```text
Show the details of a tracked project.

Usage:
  nebi project show <name> [--json]

Examples:
  nebi project show myproject           # Show project details
  nebi project show myproject --json    # Show project details in JSON format
```

```
nebi project show <name> [flags]
```

### Options

```
  -h, --help   help for show
      --json   Output as JSON
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project tags

List the tags of a project

### Synopsis

```text
List the tags of a project on this machine and the version each is on, newest
version first, with latest on the latest version. Without a project, the
project whose directory holds the current directory is listed.

Usage:
  nebi project tags [project] [--json]

Examples:
  nebi project tags myproject          # List the tags of myproject
  nebi project tags myproject --json   # The same in JSON format
```

```
nebi project tags [project] [flags]
```

### Options

```
  -h, --help   help for tags
      --json   Output as JSON
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project uninstall

Remove a project's environment

### Synopsis

```text
Remove a project's environment, the .pixi/envs directory in the project
directory. pixi.toml and pixi.lock stay, so the project can be installed again
with 'nebi project install'. The environment a failed install left behind is
removed too.

The command waits for the removal and prints its output. When it fails or is
cancelled, it prints why after the output and exits non-zero.

Usage:
  nebi project uninstall <project>

Examples:
  nebi project uninstall myproject    # Remove the environment of myproject
```

```
nebi project uninstall <project> [flags]
```

### Options

```
  -h, --help   help for uninstall
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects

## nebi project version

List, show, create, tag, delete, download and compare the versions of a project

### Synopsis

```text
List, show, create, tag, delete, download and compare the versions of a project.

A version is an immutable snapshot of a project's pixi.toml and pixi.lock. The
versions of a project are one chain: every new version is recorded on the
latest version and becomes the latest.

Wherever a command takes a version, it accepts latest, a tag, a full version ID
or a unique prefix of one of at least 4 characters. Output shows the first 7
characters of a version ID.
```

### Options

```
  -h, --help   help for version
```

### SEE ALSO

* [nebi project](#nebi-project)	 - Manage projects
* [nebi project version compare](#nebi-project-version-compare)	 - Compare two versions of a project
* [nebi project version create](#nebi-project-version-create)	 - Create a new version of a project
* [nebi project version delete](#nebi-project-version-delete)	 - Delete the latest version of a project
* [nebi project version download](#nebi-project-version-download)	 - Write a zip of a version's pixi.toml and pixi.lock
* [nebi project version list](#nebi-project-version-list)	 - List the versions of a project
* [nebi project version show](#nebi-project-version-show)	 - Show a version of a project, its environment, packages, pixi.toml or pixi.lock
* [nebi project version tag](#nebi-project-version-tag)	 - Add tags to a version or remove them

## nebi project version compare

Compare two versions of a project

### Synopsis

```text
Compare two versions of a project: what <to> has that <base> does not. Without a
project, the project whose directory holds the current directory is used.

The comparison has two parts:
  Requested   what the two pixi.toml files ask for: the requested packages of
              the default feature added, removed and changed, with the
              requirement on each side, and the channels and platforms added
              and removed. When the files also differ in what is not compared
              (other features, environments, per-platform dependencies, tasks
              and so on), it says so.
  Resolved    what the two pixi.lock files pin, for each environment and
              platform: a line of counts and the change in download size, then
              the packages added, removed and changed. A lock that cannot be
              read is reported, and the requested part is still shown. A size
              pixi.lock does not record (PyPI packages usually have none) is
              left out of the change in download size, and the line says how
              many packages that leaves out.
--requested prints the requested part only, --platform keeps one platform of
the resolved part, and --json prints the comparison as JSON. Nothing is solved
or downloaded.

<base> and <to> are each latest, a tag, a full version ID or a unique prefix of
one. On a project linked to the connected server either can also be a version
that is only on the server, named by its ID, a prefix or a server tag: its files
are read from this machine's copy of the server's line, which a refresh keeps,
and no server call is made. The two can be any versions of the project, in
either order.

Usage:
  nebi project version compare [project] <base> <to> [--platform <platform>] [--json]
  nebi project version compare [project] <base> <to> --requested

Examples:
  nebi project version compare v1 latest               # What changed from v1 to the latest version
  nebi project version compare myproject v1 v2 --requested
  nebi project version compare myproject 9f2c1e7 latest --platform linux-64
  nebi project version compare myproject v1 v2 --json
```

```
nebi project version compare [project] <base> <to> [flags]
```

### Options

```
  -h, --help              help for compare
      --json              Output as JSON
      --platform string   Only this platform in the resolved part, such as linux-64
      --requested         Print the requested part only
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project version create

Create a new version of a project

### Synopsis

```text
Create a new version of a project. It is recorded on the latest version and
becomes the latest, whatever version it starts from. Without a project, the
project whose directory holds the current directory is used. -m is required:
the description names the version.

Without --from, pixi.toml and pixi.lock as they are in the project directory
are recorded, for a pixi.toml edited by hand and solved with pixi: pixi.lock
must match pixi.toml, so run 'pixi lock' or 'pixi install' first. The version
is not installed.

With --from, the new version starts from that version's files:
  - With --manifest, its pixi.toml is the given file. nebi solves it with
    pixi lock in the project directory, starting from the --from version's
    pixi.lock, puts the files there back, and records the version. The
    project directory must not hold changes that are in no version.
  - Without --manifest, the new version is an unchanged copy of the --from
    version, recorded at once. This is how an older version becomes the
    latest again.
When the --from version is not the latest and --manifest changes it, the new
version leaves out what later versions changed, so --allow-older-base must
confirm it. An unchanged copy needs no confirmation.

--install installs the new version once it is recorded. A create that solves
or installs waits for its job and prints its output; when the job fails or is
cancelled, it prints why and exits non-zero.

Usage:
  nebi project version create [project] -m <description> [--tag <tag>]...
  nebi project version create [project] --from <version> -m <description> [--manifest <file>]
                              [--tag <tag>]... [--install] [--allow-older-base]

Examples:
  nebi project version create -m "Pinned numpy by hand"                    # Record the project directory
  nebi project version create myproject --from latest --manifest pixi.toml -m "Added pandas"  # Solve an edited pixi.toml
  nebi project version create myproject --from v1 --tag v1-again -m "Back to v1"             # Make version v1 the latest again
  nebi project version create myproject --from v1 --manifest pixi.toml --allow-older-base -m "Pandas on v1"
```

```
nebi project version create [project] [flags]
```

### Options

```
      --allow-older-base   Confirm a changed version made from a version that is not the latest, which leaves out what later versions changed; only with --from
      --from string        Version the new one starts from: latest, a tag, a full version ID or a unique prefix of one (default: record the project directory)
  -h, --help               help for create
      --install            Install the new version once it is recorded; only with --from
      --manifest string    pixi.toml for the new version, solved by nebi; only with --from
  -m, --message string     Description of the new version (required)
      --tag stringArray    Tag for the new version (may be repeated)
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project version delete

Delete the latest version of a project

### Synopsis

```text
Delete a version of a project with its tags. Only the latest version can be
deleted, and a project keeps at least one version. No file in the project
directory changes: it may then hold a pixi.toml and pixi.lock that are in no
version. The installed version cannot be deleted. Without a project, the project
whose directory holds the current directory is used.

A version that is on the server cannot be deleted: the next pull would bring
it back. A published version is deleted only with its publications: on a
terminal the command asks whether to unpublish it from its registries first,
and a no keeps what was published in the registries and forgets the
publications. Without a terminal it refuses and names the publications unless
--forget-publications is given, which forgets them without asking.

Usage:
  nebi project version delete <version> [project] [--forget-publications]

Examples:
  nebi project version delete latest                  # The latest version of the project in this directory
  nebi project version delete 9f2c1e7 myproject
  nebi project version delete latest myproject --forget-publications
```

```
nebi project version delete <version> [project] [flags]
```

### Options

```
      --forget-publications   Delete a published version, forgetting its publications; what was published stays in the registries
  -h, --help                  help for delete
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project version download

Write a zip of a version's pixi.toml and pixi.lock

### Synopsis

```text
Write a zip with the pixi.toml and pixi.lock of a version of a project, to the
file -o names or, without -o, to <project>-<short version ID>.zip in the current
directory. It is not the installed environment. An existing file is never
overwritten, and a download that fails or is interrupted leaves no file
behind. Without a project, the project whose directory holds the current
directory is used.

<version> is latest, a tag, a full version ID or a unique prefix of one. On a
project linked to the connected server it can also be a version that is only
on the server, named by its ID, a prefix or a server tag: its files are read
from this machine's copy of the server's line, with no server call.

Usage:
  nebi project version download <version> [project] [-o <file>]

Examples:
  nebi project version download latest                      # Writes <project>-<short ID>.zip here
  nebi project version download v1 myproject -o myproject-v1.zip
```

```
nebi project version download <version> [project] [-o <file>] [flags]
```

### Options

```
  -h, --help            help for download
  -o, --output string   File to write the zip to (default: <project>-<short version ID>.zip in the current directory)
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project version list

List the versions of a project

### Synopsis

```text
List the versions of a project, newest first: the latest version, then the
version it is recorded on, and so on back to the first version. Each row shows
the description, the tags (latest on the latest version), the short version ID,
how the version came to this machine, its author, when it was created, and
whether it is installed. Without a project, the project whose directory holds
the current directory is listed.

On a project linked to the connected server, the list also holds the versions
that are on the server only, and two more columns: SYNC says where each
version is (on server, to push, needs rebase or server only, with "newest" on
the server's latest version), and SERVER TAGS the server's tags on it. They
are read from this machine's copy of the server project: no server call is
made.

Usage:
  nebi project version list [project] [--json]

Examples:
  nebi project version list                    # The versions of the project in this directory
  nebi project version list myproject          # The versions of myproject
  nebi project version list myproject --json   # The same in JSON format
```

```
nebi project version list [project] [flags]
```

### Options

```
  -h, --help   help for list
      --json   Output as JSON
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project version show

Show a version of a project, its environment, packages, pixi.toml or pixi.lock

### Synopsis

```text
Show a version of a project: its full ID, description, tags, the version it is
recorded on, how it came to this machine, its author, when it was created,
whether it is installed and its content hash. Without a project, the project
whose directory holds the current directory is used.

Instead of the version itself:
  --spec       prints its environment specification, read from its pixi.toml:
               the platforms, the channels and the requested packages of the
               default feature, and the tables it does not show.
  --packages   prints the packages its pixi.lock resolved, for each environment
               and platform, with their download sizes; --platform keeps one
               platform. A size pixi.lock does not record (PyPI packages
               usually have none) is shown as -, and the total is then a lower
               bound. Nothing is solved or downloaded.
  --manifest   prints its pixi.toml, as it was recorded.
  --lock       prints its pixi.lock, as it was recorded.
--json prints the version, the specification or the packages as JSON.

<version> is latest, a tag, a full version ID or a unique prefix of one. On a
project linked to the connected server it can also be a version that is only
on the server, named by its ID, a prefix or a server tag: --spec and
--packages read it from this machine's copy of the server's line, which a
refresh keeps, and make no server call.

Usage:
  nebi project version show <version> [project] [--json | --manifest | --lock]
  nebi project version show <version> [project] --spec [--json]
  nebi project version show <version> [project] --packages [--platform <platform>] [--json]

Examples:
  nebi project version show latest                  # The latest version of the project in this directory
  nebi project version show v1 myproject            # The version of myproject tagged v1
  nebi project version show 9f2c1e7 myproject --json
  nebi project version show v1 myproject --manifest > pixi.toml
  nebi project version show latest myproject --spec
  nebi project version show latest myproject --packages --platform linux-64
```

```
nebi project version show <version> [project] [flags]
```

### Options

```
  -h, --help              help for show
      --json              Output as JSON
      --lock              Print the version's pixi.lock
      --manifest          Print the version's pixi.toml
      --packages          Print the packages the version's pixi.lock resolved
      --platform string   With --packages, only this platform, such as linux-64
      --spec              Print the version's environment specification
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi project version tag

Add tags to a version or remove them

### Synopsis

```text
Add tags to a version of a project, or remove them. A tag names one version of
the project: a tag that is on another version needs --move to move it to this
one. --remove fails when the tag is not on this version, and the version
stays. Tags are this machine's: the command makes no server call. latest is
reserved: it always names the latest version.

--add and --remove can be repeated and given together. The tags are added
first and then removed, one at a time, and each change is printed.

Tag names are up to 128 letters, digits, '_', '.' and '-', not starting with
'.' or '-', and not starting with sha-, which is reserved. Without a project,
the project whose directory holds the current directory is used.

Usage:
  nebi project version tag <version> [project] [--add <tag>]... [--remove <tag>]... [--move]

Examples:
  nebi project version tag latest --add stable                   # Tag the latest version stable
  nebi project version tag 9f2c1e7 myproject --add stable --move # Move stable to version 9f2c1e7
  nebi project version tag v1 myproject --remove v1              # Remove the tag v1
```

```
nebi project version tag <version> [project] [--add <tag>]... [--remove <tag>]... [--move] [flags]
```

### Options

```
      --add stringArray      Tag to put on the version (may be repeated)
  -h, --help                 help for tag
      --move                 Move an --add tag that is on another version to this one
      --remove stringArray   Tag to remove from the version (may be repeated)
```

### SEE ALSO

* [nebi project version](#nebi-project-version)	 - List, show, create, tag, delete, download and compare the versions of a project

## nebi publish

Publish a version of a project to OCI registries

### Synopsis

```text
Publish a recorded version of a project to one or more registries of this
machine, with the credentials stored here. The version's pixi.toml and
pixi.lock are published as they were recorded: changes on disk that are in no
version are not published. Without a project, the project whose directory
holds the current directory is published.

--version names the version: latest (the default), a tag, a full version ID or
a unique prefix of one. --registry names a registry and can be repeated to
publish to several. It can be left out when exactly one registry is
configured.

In each registry the version is published under the reference it already has
there, or by default <namespace>/<project name>:<short version ID>. --repo and
--tag override the repository and the tag. They are refused with more than one
--registry, since each registry may need its own: publish to one registry at a
time instead.

The command waits for the publish, then prints one line per registry with the
reference and the digest, or the error. It exits non-zero when any registry
failed; the others are published all the same.

Usage:
  nebi publish [project] [--version <ref>] [--registry <name>]... [--repo <repository>] [--tag <tag>]

Examples:
  nebi publish myproject                                        # Publish the latest version to the one registry
  nebi publish myproject --version v1 --registry ghcr           # Publish the version tagged v1 to ghcr
  nebi publish myproject --registry ghcr --registry quay        # Publish to two registries
  nebi publish myproject --registry ghcr --repo team/env --tag stable
```

```
nebi publish [project] [flags]
```

### Options

```
  -h, --help                   help for publish
      --registry stringArray   Name of a registry to publish to (may be repeated; required unless exactly one registry is configured)
      --repo string            Repository, with no host (default: <namespace>/<project name>); only with one registry
      --tag string             Tag (default: the short version ID); only with one registry
      --version string         Version to publish: latest, a tag, a full version ID or a unique prefix of one (default "latest")
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi pull

Pull a project's versions from the server

### Synopsis

```text
Pull the server's versions of a project that are not on this machine, up to the
server's latest or the version --version names, with the server's tag changes.
Nothing is installed and no file in the project directory changes. Without a
project, the project whose directory holds the current directory is used.

--version takes a version ID, a unique prefix of one, or a tag. A tag on the
server comes before a tag of the same name here, since a pull takes the
server's versions; 'nebi project version show' takes the tag here first. A
version that is neither here nor on the server is not found.

A tag that was changed here is left as it is: on a terminal the command asks
whether to put such tags where the server has them; without a terminal it
leaves them and prints which differ. --reset-tags puts them where the server
has them without asking.

When this machine has versions that are not on the server and are not based
on the server's latest version, nothing is pulled: the command prints the
server's versions this machine is missing and the two ways forward, 'nebi
rebase' and 'nebi pull --discard-unpushed'.

--discard-unpushed deletes the versions that are not on the server and pulls
the server's: the work in them is lost. It asks for confirmation unless --force
is given, and refuses without a terminal unless --force is given. When one of
those versions is published, it asks whether to unpublish it first; without a
terminal it refuses unless --forget-publications is given, which forgets the
publications and leaves what was published in the registries.

With --json, stdout carries exactly one JSON value when the command succeeds:
the finished job, or {"nothing_to_do": "pull"} when there was nothing to pull. It
carries nothing when the command fails; the error goes to stderr.

Usage:
  nebi pull [project] [--version <version>] [--reset-tags] [--json]
  nebi pull [project] --discard-unpushed [--force] [--forget-publications] [--json]

Examples:
  nebi pull                                  # The project in this directory
  nebi pull myproject --version stable       # Pull up to the server's version tagged stable
  nebi pull myproject --discard-unpushed     # Take the server's versions instead of the unpushed ones
```

```
nebi pull [project] [flags]
```

### Options

```
      --discard-unpushed      Delete the versions that are not on the server and pull the server's
      --force                 With --discard-unpushed, do not ask for confirmation
      --forget-publications   With --discard-unpushed, delete published versions too, forgetting their publications
  -h, --help                  help for pull
      --json                  Output the finished pull or reset job, or that there was nothing to pull, as JSON
      --reset-tags            Put the tags changed here where the server has them, without asking
      --version string        Version to pull, with the versions before it: a version ID, a unique prefix of one, or a tag on the server or here, the server's first (default: the server's latest)
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi push

Push a project's versions to the server

### Synopsis

```text
Push a project's versions to the connected server: the newest version, or the one
--version names, with every version it is based on that is not on the server,
oldest first, then the tags changed here, then the publication records that
changed, also when there is no version to push. Without a project, the project
whose directory holds the current directory is used.

A project that is not linked to a server project gets one, named --name or the
project's name, and the link.

The server takes only versions that build on its latest version. When it has
versions this machine does not have, the push is refused: the command prints
them, who pushed each, when and what it changed, and two ways forward, 'nebi
rebase' and 'nebi pull --discard-unpushed'.

A tag that was changed here and on the server is a conflict: on a terminal
the command asks about each, and a yes puts the server's tag where this
machine has it. Without a terminal it fails and names the tags.

With --json, stdout carries exactly one JSON value when the command succeeds:
the finished job, or {"nothing_to_do": "push"} when there was nothing to push. It
carries nothing when the command fails; the error goes to stderr.

Usage:
  nebi push [project] [--version <version>] [--name <server name>] [--json]

Examples:
  nebi push                            # The project in this directory
  nebi push myproject --name team-env  # First push, under another name
  nebi push myproject --version v2     # Push up to the version tagged v2
```

```
nebi push [project] [flags]
```

### Options

```
  -h, --help             help for push
      --json             Output the finished push job, or that there was nothing to push, as JSON
      --name string      Name of the server project the first push creates (default: the project's name)
      --version string   Version to push, with the versions before it: latest, a tag, a full version ID or a unique prefix of one (default: the newest)
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi rebase

Record the unpushed versions again on top of the server's

### Synopsis

```text
Pull the server's versions that are not on this machine and record every
version that is not on the server again on top of the server's latest version,
in order, with the same files, author and description. Each gets a new ID; its
tags, the installed marker and its publications follow it. No file in the
project directory changes and nothing is pushed: push them after. Without a
project, the project whose directory holds the current directory is used.

The command prints each version's old and new ID.

With --json, stdout carries exactly one JSON value when the command succeeds:
the finished job, or {"nothing_to_do": "rebase"} when there was nothing to rebase. It
carries nothing when the command fails; the error goes to stderr.

Usage:
  nebi rebase [project] [--json]

Examples:
  nebi rebase              # The project in this directory
  nebi rebase myproject
```

```
nebi rebase [project] [flags]
```

### Options

```
  -h, --help   help for rebase
      --json   Output the finished rebase job, or that there was nothing to rebase, as JSON
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi registry

Manage the OCI registries this machine publishes to and imports from

### Synopsis

```text
Manage the OCI registries this machine publishes to and imports from.

Registries belong to this machine: the nebi app and the CLI share one list.
A registry is named by its name on the command line.

Passwords and tokens are kept in the OS keyring or, when NEBI_SECRETS_KEY is
set, in a file in the data directory encrypted with that key. They are never
shown, and never taken from a flag value: give one with --password-stdin, or
type it at the prompt that --username shows on a terminal. With no keyring and
no NEBI_SECRETS_KEY, a registry can be added, but not with a password.
```

### Options

```
  -h, --help   help for registry
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi
* [nebi registry add](#nebi-registry-add)	 - Add a registry
* [nebi registry browse](#nebi-registry-browse)	 - List a registry's repositories, or a repository's tags
* [nebi registry check](#nebi-registry-check)	 - Check that a registry answers and accepts the stored credentials
* [nebi registry list](#nebi-registry-list)	 - List registries
* [nebi registry remove](#nebi-registry-remove)	 - Remove a registry
* [nebi registry update](#nebi-registry-update)	 - Change a registry's name, namespace, username or password

## nebi registry add

Add a registry

### Synopsis

```text
Add an OCI registry to this machine.

--url is a host with an optional scheme and path, such as ghcr.io,
https://quay.io/nebari or http://localhost:5000. Only http:// means plain HTTP.
The path is the namespace repositories go under by default; --namespace
overrides it.

The password or token is read from stdin with --password-stdin. When
--username is given without it and the input is a terminal, it is asked for,
with no echo. It is never taken from a flag value.

Usage:
  nebi registry add --name <name> --url <url> [--namespace <namespace>] [--username <user>] [--password-stdin]

Examples:
  nebi registry add --name ghcr --url ghcr.io/myorg                         # Add a registry without credentials
  nebi registry add --name ghcr --url ghcr.io/myorg --username me           # Ask for the password
  echo "$TOKEN" | nebi registry add --name ghcr --url ghcr.io --username me --password-stdin
```

```
nebi registry add [flags]
```

### Options

```
  -h, --help               help for add
      --name string        Name of the registry (required)
      --namespace string   Namespace repositories go under by default; overrides the path in --url
      --password-stdin     Read the password or token from stdin
      --url string         Registry URL, such as ghcr.io/myorg or http://localhost:5000 (required)
      --username string    Username; on a terminal, the password is asked for unless --password-stdin is given
```

### SEE ALSO

* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from

## nebi registry browse

List a registry's repositories, or a repository's tags

### Synopsis

```text
List the repositories under a registry's namespace, or, with a repository,
that repository's tags and the digest each names. The registry is read with
its stored credentials.

At most 1,000 entries are shown; when there are more, a line after the list
says so, and anything not shown can still be imported by its reference. The
list is not filtered down to nebi bundles: 'nebi import' reports one that is
not.

Some registries, such as Docker Hub, do not list their repositories, and
quay.io lists none under a namespace. Their tags can still be listed one
repository at a time. ghcr.io lists every repository it hosts, so give its
registry a namespace.

Usage:
  nebi registry browse <name> [<repository>] [--json]

Examples:
  nebi registry browse ghcr                       # List the repositories
  nebi registry browse ghcr nebari-dev/my-env     # List a repository's tags
  nebi registry browse ghcr --json                # List the repositories in JSON format
```

```
nebi registry browse <name> [<repository>] [flags]
```

### Options

```
  -h, --help   help for browse
      --json   Output as JSON
```

### SEE ALSO

* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from

## nebi registry check

Check that a registry answers and accepts the stored credentials

### Synopsis

```text
Check that a registry can be reached and accepts the stored username and
password. With no stored password, it only checks that the registry answers.
It does not check that the credentials may push to the namespace.

Usage:
  nebi registry check <name>

Examples:
  nebi registry check ghcr    # Check the registry called ghcr
```

```
nebi registry check <name> [flags]
```

### Options

```
  -h, --help   help for check
```

### SEE ALSO

* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from

## nebi registry list

List registries

### Synopsis

```text
List the registries of this machine with their host, namespace, username and
whether a password is stored. The password itself is never shown.

Usage:
  nebi registry list [--json]

Examples:
  nebi registry list           # List registries
  nebi registry list --json    # List registries in JSON format
```

```
nebi registry list [flags]
```

### Options

```
  -h, --help   help for list
      --json   Output as JSON
```

### SEE ALSO

* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from

## nebi registry remove

Remove a registry

### Synopsis

```text
Remove a registry and its stored password from this machine. What was
published to the registry stays there.

Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi registry remove <name> [--force]

Examples:
  nebi registry remove ghcr            # Remove a registry, after confirmation
  nebi registry remove ghcr --force    # Remove a registry without confirmation
```

```
nebi registry remove <name> [flags]
```

### Options

```
  -f, --force   Skip the confirmation prompt
  -h, --help    help for remove
```

### SEE ALSO

* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from

## nebi registry update

Change a registry's name, namespace, username or password

### Synopsis

```text
Change a registry's name, namespace, username or password. What is not given
is left as it is, so the password does not have to be given again. The host
cannot be changed: remove the registry and add it again.

The new password or token is read from stdin with --password-stdin. When
--username is given without it and the input is a terminal, it is asked for,
with no echo; an empty answer keeps the stored one. --clear-password deletes
the stored one.

Once a registry has refused to delete published content, 'nebi unpublish' is
refused there without asking it. After the registry's settings change,
--reset-unpublish lets the next unpublish ask it again.

Usage:
  nebi registry update <name> [--name <new-name>] [--namespace <namespace>] [--username <user>]
                              [--password-stdin] [--clear-password] [--reset-unpublish]

Examples:
  nebi registry update ghcr --name github                         # Rename a registry
  echo "$TOKEN" | nebi registry update ghcr --password-stdin      # Replace the password
  nebi registry update ghcr --username "" --clear-password        # Use the registry anonymously
  nebi registry update ghcr --reset-unpublish                     # Let unpublish ask the registry again
```

```
nebi registry update <name> [flags]
```

### Options

```
      --clear-password     Delete the stored password or token
  -h, --help               help for update
      --name string        New name of the registry
      --namespace string   Namespace repositories go under by default; empty for none
      --password-stdin     Read the new password or token from stdin
      --reset-unpublish    Forget that the registry refused to unpublish, so the next unpublish asks it again
      --username string    Username, empty for anonymous access; on a terminal, the password is asked for unless --password-stdin or --clear-password is given
```

### SEE ALSO

* [nebi registry](#nebi-registry)	 - Manage the OCI registries this machine publishes to and imports from

## nebi server

Connect this machine to a nebi server

### Synopsis

```text
Connect this machine to a nebi server, see the connection, and disconnect; list
the server's projects ('nebi server project'), and a local project's links to
them ('nebi server link'). A server project is imported with
'nebi import --from-server'.

This machine is connected to at most one server at a time, and the nebi app and
the CLI share the connection. Connecting to another server replaces it.

Most servers need a sign-in: 'nebi server connect' shows a page and a code to
approve in a browser, and keeps a refresh token so the connection lasts. A job
with nobody at a browser passes an access token from the server's identity
provider on stdin with --token-stdin instead; nebi does not refresh that token
itself (see NEBI_SERVER_TOKEN_HELPER in 'nebi server connect --help').

A dummy server (auth.type dummy, for development and testing) has no identity
provider: 'nebi server connect --user <name>' connects to it as that user, and
the client makes an unsigned token for each request.

Tokens are kept in the OS keyring or, when NEBI_SECRETS_KEY is set, in a file in
the data directory encrypted with that key. They are never shown, and never
taken from a flag value. With no keyring and no NEBI_SECRETS_KEY, only a dummy
server can be connected, with --user.
```

### Options

```
  -h, --help   help for server
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi
* [nebi server connect](#nebi-server-connect)	 - Connect to a nebi server
* [nebi server disconnect](#nebi-server-disconnect)	 - Disconnect from the server
* [nebi server link](#nebi-server-link)	 - Show and remove a local project's links to server projects
* [nebi server project](#nebi-server-project)	 - List the projects on the connected server
* [nebi server status](#nebi-server-status)	 - Show the server connection

## nebi server connect

Connect to a nebi server

### Synopsis

```text
Connect this machine to the nebi server at <url>.

<url> is the server's address, such as nebi.example.com or
https://nebi.example.com/base; with no scheme it is https://. A URL with a user
name, a password, a query or a fragment is refused: pass a token on stdin.

The command asks the server how it authenticates first. For a server with an
identity provider, it starts a sign-in: it prints a page and a code, opens the
page in a browser when it can, and waits until the sign-in is approved there.
Ctrl-C cancels the sign-in.

A dummy server (auth.type dummy) is for development and testing: it believes
any token that names a user. The command connects to it as --user, or as the
OS user name when --user is not given, in each group named by --group, which
can be repeated. A group the server lists in auth.oidc_admin_groups makes the
user an admin. The client makes an unsigned token for each request, so nothing
is kept in the OS keyring or the file of NEBI_SECRETS_KEY. --user and --group
are an error on any other server.

With --token-stdin it reads an access token from the server's identity provider
on stdin and connects with it, without a browser; on a dummy server any JWT
with a user claim works. nebi cannot refresh that token: once it expires,
connect again with a new one. A host that signs the user in itself (JupyterHub,
for one) sets NEBI_SERVER_TOKEN_HELPER to a program that prints a new access
token for the same user; nebi then runs it when the token is about to expire or
the server refuses it, and the connection lasts.

A connection to another server is replaced only when the new one succeeds.
Local projects are not touched.

Usage:
  nebi server connect <url> [--token-stdin | --user <name> [--group <name>]...]

Examples:
  nebi server connect nebi.example.com                             # Sign in through a browser
  echo "$ACCESS_TOKEN" | nebi server connect nebi.example.com --token-stdin
  nebi server connect http://localhost:8460                        # A local dummy server, as the OS user
  nebi server connect http://localhost:8460 --user alice --group admin  # As alice, an admin
```

```
nebi server connect <url> [flags]
```

### Options

```
      --group stringArray   A group the user is in on a dummy server; can be repeated
  -h, --help                help for connect
      --token-stdin         Read an access token from stdin and connect with it, without a sign-in
      --user string         The user to connect to a dummy server as (default: the OS user name)
```

### SEE ALSO

* [nebi server](#nebi-server)	 - Connect this machine to a nebi server

## nebi server disconnect

Disconnect from the server

### Synopsis

```text
Disconnect this machine from its server: remove the connection, its tokens and
this machine's copy of the server project list. The server is not contacted.

Local projects and their versions stay on this machine. Connecting to the same
server again picks them up.

Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi server disconnect [--force]

Examples:
  nebi server disconnect            # Disconnect, after confirmation
  nebi server disconnect --force    # Disconnect without confirmation
```

```
nebi server disconnect [flags]
```

### Options

```
  -f, --force   Skip the confirmation prompt
  -h, --help    help for disconnect
```

### SEE ALSO

* [nebi server](#nebi-server)	 - Connect this machine to a nebi server

## nebi server link

Show and remove a local project's links to server projects

### Synopsis

```text
Show and remove a local project's links to projects on nebi servers.

A local project is linked to a server project when it was imported from it or
pushed to it. It has at most one link per server; only the link to the
connected server syncs. The commands read and change this machine only.
```

### Options

```
  -h, --help   help for link
```

### SEE ALSO

* [nebi server](#nebi-server)	 - Connect this machine to a nebi server
* [nebi server link list](#nebi-server-link-list)	 - List a local project's server links
* [nebi server link remove](#nebi-server-link-remove)	 - Remove a local project's server link

## nebi server link list

List a local project's server links

### Synopsis

```text
List the links of the local project <project> to projects on nebi servers:
for each, the server, the server project's name, your role, the sync state and
when the server's versions were last read. A server project that was deleted,
or is no longer shared with you, is shown as such, with since when.

It reads this machine only, and works with no connection.

Usage:
  nebi server link list <project> [--json]

Examples:
  nebi server link list data-science
  nebi server link list data-science --json
```

```
nebi server link list <project> [flags]
```

### Options

```
  -h, --help   help for list
      --json   Output as JSON
```

### SEE ALSO

* [nebi server link](#nebi-server-link)	 - Show and remove a local project's links to server projects

## nebi server link remove

Remove a local project's server link

### Synopsis

```text
Remove the link of the local project <project> to a project on a nebi server,
and this machine's copy of that server project's versions.

Nothing is deleted, here or on the server: the project keeps its versions, tags
and files, and the server project stays as it is. The project is then not
linked to that server, and a later push creates a new server project.

--server picks the link when the project has links to several servers.
Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi server link remove <project> [--server <url>] [--force]

Examples:
  nebi server link remove data-science
  nebi server link remove data-science --server nebi.example.com --force
```

```
nebi server link remove <project> [flags]
```

### Options

```
  -f, --force           Skip the confirmation prompt
  -h, --help            help for remove
      --server string   URL of the server whose link to remove, when the project has several
```

### SEE ALSO

* [nebi server link](#nebi-server-link)	 - Show and remove a local project's links to server projects

## nebi server project

List the projects on the connected server

### Synopsis

```text
List the projects you can view on the connected server, and show one.

This machine keeps a copy of the server's project list: the commands read it
and do not contact the server, unless --refresh is given. A server project is
named by its name or its ID. A name that the copy does not hold makes the
command read the list from the server once.

A server project is imported with 'nebi import --from-server <project>'. No
command deletes a project on the server.
```

### Options

```
  -h, --help   help for project
```

### SEE ALSO

* [nebi server](#nebi-server)	 - Connect this machine to a nebi server
* [nebi server project access](#nebi-server-project-access)	 - List and change who has access to a project on the connected server
* [nebi server project list](#nebi-server-project-list)	 - List the projects on the connected server
* [nebi server project show](#nebi-server-project-show)	 - Show a project on the connected server

## nebi server project access

List and change who has access to a project on the connected server

### Synopsis

```text
List and change who has access to a project on the connected server.

A user or a group has one of three roles on a project: Owner (owner), Can edit
(edit) or Can view (view). A user has the highest role of their own and their
groups'. Owners and server admins change who has access; anyone can remove their
own. A project always keeps an owner, a user or a group.

Each command asks the server: nothing is kept on this machine. A server project
is named by its name or its ID, as in 'nebi server project show'.
```

### Options

```
  -h, --help   help for access
```

### SEE ALSO

* [nebi server project](#nebi-server-project)	 - List the projects on the connected server
* [nebi server project access list](#nebi-server-project-access-list)	 - List who has access to a project on the connected server
* [nebi server project access remove](#nebi-server-project-access-remove)	 - Remove a user's or a group's access to a project on the connected server
* [nebi server project access set](#nebi-server-project-access-set)	 - Give a user or a group a role on a project on the connected server

## nebi server project access list

List who has access to a project on the connected server

### Synopsis

```text
List who has access to the server project <project>: each user and group with
its role, who gave it and when, users first; then your role, and whether you
can change who has access.

Usage:
  nebi server project access list <project> [--json]

Examples:
  nebi server project access list data-science
  nebi server project access list data-science --json
```

```
nebi server project access list <project> [flags]
```

### Options

```
  -h, --help   help for list
      --json   Output as JSON
```

### SEE ALSO

* [nebi server project access](#nebi-server-project-access)	 - List and change who has access to a project on the connected server

## nebi server project access remove

Remove a user's or a group's access to a project on the connected server

### Synopsis

```text
Remove the role of the user <name>, or of the group <name> with --group, on the
server project <project>. Only an owner of the project or a server admin can,
except for your own role, which you can always remove. A user keeps the roles
their groups have. Removing the project's last owner is refused.

<name> is found as for 'nebi server project access set'. Nothing changes on this
machine: a local project linked to the server project stays linked.

Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi server project access remove <project> <name> [--group] [--force]

Examples:
  nebi server project access remove data-science alice
  nebi server project access remove data-science data-team --group --force
```

```
nebi server project access remove <project> <name> [flags]
```

### Options

```
  -f, --force   Skip the confirmation prompt
      --group   <name> is a group, not a user
  -h, --help    help for remove
```

### SEE ALSO

* [nebi server project access](#nebi-server-project-access)	 - List and change who has access to a project on the connected server

## nebi server project access set

Give a user or a group a role on a project on the connected server

### Synopsis

```text
Give the user <name>, or the group <name> with --group, the role <role> on the
server project <project>, or change the role they have. <role> is owner (Owner),
edit (Can edit) or view (Can view). Only an owner of the project or a server
admin can.

<name> is a username or a group name, exactly as the server has it. Only a user
who has signed in to the server once, and a group a sign-in listed, can be
found. A name that several users or groups have is named by its ID instead.

Lowering the project's last owner is refused: give Owner to another user or
group first.

Usage:
  nebi server project access set <project> <name> <role> [--group] [--json]

Examples:
  nebi server project access set data-science alice edit
  nebi server project access set data-science data-team view --group
  nebi server project access set data-science bob owner --json
```

```
nebi server project access set <project> <name> <role> [flags]
```

### Options

```
      --group   <name> is a group, not a user
  -h, --help    help for set
      --json    Output as JSON
```

### SEE ALSO

* [nebi server project access](#nebi-server-project-access)	 - List and change who has access to a project on the connected server

## nebi server project list

List the projects on the connected server

### Synopsis

```text
List the projects you can view on the connected server: each with its owners,
your role, its latest version and when it was pushed, and the local projects
linked to it; then when the list was last read from the server.

The list is this machine's copy and the server is not contacted. --refresh
reads it from the server first. --search keeps the projects whose name contains
the text, ignoring case.

Usage:
  nebi server project list [--search <text>] [--refresh] [--json]

Examples:
  nebi server project list                    # The copy of the list
  nebi server project list --refresh          # Read the list from the server
  nebi server project list --search data      # Projects whose name contains "data"
  nebi server project list --json             # The list in JSON format
```

```
nebi server project list [flags]
```

### Options

```
  -h, --help            help for list
      --json            Output as JSON
      --refresh         Read the list from the server first
      --search string   Keep the projects whose name contains this text, ignoring case
```

### SEE ALSO

* [nebi server project](#nebi-server-project)	 - List the projects on the connected server

## nebi server project show

Show a project on the connected server

### Synopsis

```text
Read a project from the connected server and show it: its owners, your role,
its versions and its latest version, and the local projects linked to it.

<project> is the server project's name or its ID.

Usage:
  nebi server project show <project> [--json]

Examples:
  nebi server project show data-science
  nebi server project show 7c4b2a10-3e5f-4d6a-9b8c-1d2e3f4a5b6c --json
```

```
nebi server project show <project> [flags]
```

### Options

```
  -h, --help   help for show
      --json   Output as JSON
```

### SEE ALSO

* [nebi server project](#nebi-server-project)	 - List the projects on the connected server

## nebi server status

Show the server connection

### Synopsis

```text
Show the server this machine is connected to: its URL, how the client
authenticates, who it is signed in as, whether the credentials have expired,
since when the server could not be reached, and when the server project list
was last read.

It shows what is stored and does not contact the server: connected means a URL
and credentials are stored, not that the server answers. --verify asks the
server who the client is, with the stored credentials, and updates the
connection.

With no connection it says so and succeeds.

Usage:
  nebi server status [--verify] [--json]

Examples:
  nebi server status             # Show the stored connection
  nebi server status --verify    # Check it with the server
  nebi server status --json      # The connection in JSON format
```

```
nebi server status [flags]
```

### Options

```
  -h, --help     help for status
      --json     Output as JSON
      --verify   Check the connection with the server
```

### SEE ALSO

* [nebi server](#nebi-server)	 - Connect this machine to a nebi server

## nebi status

Show where a project is relative to the server

### Synopsis

```text
Show where a project is relative to the connected server: whether it is linked to
a server project, the versions that are not on the server, the server's
versions that are not on this machine, with who pushed each, when, and what
it changed, the tags that are not in sync, and how many publication records a
push would send. Without a project, the project whose directory holds the
current directory is shown.

It reads this machine's copy of the server project, which the app refreshes
about once a minute, and makes no server call; --refresh reads the server
first.

Usage:
  nebi status [project] [--refresh] [--json]

Examples:
  nebi status                    # The project in this directory
  nebi status myproject --refresh
  nebi status myproject --json
```

```
nebi status [project] [flags]
```

### Options

```
  -h, --help      help for status
      --json      Output as JSON
      --refresh   Read the server first
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi unpublish

Delete a published version from a registry

### Synopsis

```text
Delete a published version of a project from a registry, or with --forget,
only forget on this machine that it was published.

Unpublish deletes the published content from the registry by its digest, not
just the tag: every tag on that content, also tags that other machines or
tools added, and every pull by its digest stop working. It does not ask for
confirmation, in a terminal or in a script. Some registries do not allow
deletes; then the version stays published, and --forget drops the record.

--forget deletes this machine's record of the publication and leaves the
published content in the registry. It sends nothing to the registry, so it
also works when the registry was removed from this machine or cannot delete.

--version names the version: latest, a tag, a full version ID or a unique
prefix of one. --registry names the registry. For a publication whose registry
was removed from this machine, give its host, or its full reference, as
'nebi project publications' shows them. Without a project, the project whose
directory holds the current directory is used.

Usage:
  nebi unpublish [project] --version <ref> --registry <name> [--forget]

Examples:
  nebi unpublish myproject --version v1 --registry ghcr             # Delete version v1 from ghcr
  nebi unpublish myproject --version v1 --registry ghcr --forget    # Forget it and leave it in ghcr
```

```
nebi unpublish [project] --version <ref> --registry <name> [flags]
```

### Options

```
      --forget            Only delete this machine's record; the published content stays in the registry
  -h, --help              help for unpublish
      --registry string   Name of the registry to unpublish from (required)
      --version string    Version to unpublish: latest, a tag, a full version ID or a unique prefix of one (required)
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi

## nebi version

Print the version

### Synopsis

```text
Print the version and the git commit of the nebi executable.
```

```
nebi version [flags]
```

### Options

```
  -h, --help   help for version
```

### SEE ALSO

* [nebi](#nebi)	 - Nebi - project management for Pixi
