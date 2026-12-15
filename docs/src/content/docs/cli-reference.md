---
title: "CLI Reference"
---

Nebi's CLI is `nebi`. Every command prints its full description, flags and examples with `--help`, for example `nebi project create --help`.

The CLI, `nebi-web` and the desktop app share one data directory, and with it one list of projects, registries and server connection. While the app runs, a `nebi` command sends its work to the app; when it does not, the command does the work itself.

Wherever a command takes a version, it accepts `latest`, a tag, a full version ID or a unique prefix of one. Commands that take an optional `[project]` use the project whose directory holds the current directory when it is left out.

## Projects

| Command | Description |
|---------|-------------|
| `nebi project create <name>` | Create a project from `--platform`, `--channel` and `--package`, or from an existing file with `--from-file <pixi.toml>`. `--path` sets the directory. `--adopt <directory>` makes a project of an existing pixi project in place. `-d`/`--description`, the first version's description, is required |
| `nebi project list` | List projects |
| `nebi project show <name>` | Show a project, including its directory |
| `nebi project rename <name> <new-name>` | Rename a project |
| `nebi project delete <name>` | Delete a project; `--delete-files` also removes its directory |
| `nebi project install <project>` | Install a version of a project (`--version`) into its directory |
| `nebi project uninstall <project>` | Remove a project's environment |
| `nebi project tags [project]` | List a project's tags and the version each is on |
| `nebi project publications [project]` | List where a project's versions are published |

## Versions

| Command | Description |
|---------|-------------|
| `nebi project version list [project]` | List the versions of a project, newest first |
| `nebi project version show <version> [project]` | Show a version, or its `--spec`, `--packages`, `--manifest` or `--lock` |
| `nebi project version create [project]` | Record the project directory as a new version, or with `--from <version>` make a new version from an older one. `-m`/`--message`, the new version's description, is required |
| `nebi project version tag <version> [project]` | Add tags to a version (`--add`) or remove them (`--remove`) |
| `nebi project version delete <version> [project]` | Delete the latest version |
| `nebi project version download <version> [project]` | Write a zip of a version's `pixi.toml` and `pixi.lock` |

## Registries

| Command | Description |
|---------|-------------|
| `nebi registry add` | Add an OCI registry |
| `nebi registry list` | List registries |
| `nebi registry update <name>` | Change a registry's name, namespace, username or password |
| `nebi registry remove <name>` | Remove a registry |
| `nebi registry check <name>` | Check that a registry answers and accepts the stored credentials |
| `nebi registry browse <name> [repository]` | List a registry's repositories, or a repository's tags |
| `nebi publish [project]` | Publish a version to one or more registries |
| `nebi unpublish [project]` | Delete a published version from a registry |
| `nebi import <reference> --name <name>` | Import a bundle from a registry as a new project |

## Server

| Command | Description |
|---------|-------------|
| `nebi server connect <url>` | Connect this machine to a Nebi server (`--token-stdin` for automation) |
| `nebi server status` | Show the server connection |
| `nebi server disconnect` | Disconnect from the server |
| `nebi server project list` | List the projects on the connected server |
| `nebi server project show <project>` | Show a project on the connected server |
| `nebi server link list <project>` | List a local project's links to server projects |
| `nebi server link remove <project>` | Remove a local project's link to a server project |
| `nebi import --from-server <project>` | Import a server project as a new local project |
| `nebi status [project]` | Show where a project is relative to the server |
| `nebi push [project]` | Push a project's versions to the server |
| `nebi pull [project]` | Pull the server's versions of a project |
| `nebi rebase [project]` | Record the versions that are not on the server again on top of the server's |

## Jobs

Creating, installing, publishing and importing run as background jobs. A command waits for its job and prints its output.

| Command | Description |
|---------|-------------|
| `nebi job list` | List the jobs the running app keeps |
| `nebi job show <id>` | Show a job |
| `nebi job logs <id>` | Print a job's output; `--follow` follows it |
| `nebi job cancel <id>` | Cancel a job |

## Other

| Command | Description |
|---------|-------------|
| `nebi version`, `nebi --version` | Print the version and the commit |
| `nebi completion <shell>` | Print a completion script for command and flag names, for bash, zsh, fish or powershell |

## Environment variables

| Variable | Description |
|----------|-------------|
| `NEBI_DATA_DIR` | The data directory (default: the OS application data directory) |
| `NEBI_PROJECTS_DIR` | Where new projects go when no path is given (default: `~/nebi-projects`) |
| `NEBI_PIXI_PATH` | The pixi binary to use |
| `NEBI_SECRETS_KEY` | Keep registry passwords and server tokens in a file in the data directory, encrypted with this key of at least 32 characters, instead of the OS keyring |

## Exit codes

A command exits with 0 when it succeeds and 1 when it fails. It exits with 130 when Ctrl-C detaches it from a job that keeps running in the app, or cancels the sign-in of `nebi server connect`.
