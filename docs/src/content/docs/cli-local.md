---
title: "Local CLI Workflows"
---

Nebi keeps versions of Pixi workspaces on your machine, and publishes them to OCI registries. This guide covers the workflows that need no server. Every command and flag is in the [CLI reference](/cli-reference/).

> **Note:** Nebi currently only supports `pixi.toml` manifests. Pixi projects using `pyproject.toml` (with `[tool.pixi.*]` tables) are not yet supported.

## Create a Project

A Nebi project is a directory with a `pixi.toml` and a `pixi.lock`, and the versions Nebi recorded of them. `nebi project create` writes a new `pixi.toml`, solves it with `pixi lock`, and records the result as the project's first version. `-d` describes that first version and is required:

```bash
nebi project create my-data-project -d "Python and numpy" --platform linux-64 --platform osx-arm64 --channel conda-forge --package python --package numpy --tag v1
```

```text title="Output (trimmed)"
Creating project "my-data-project" at ~/nebi-projects/my-data-project
✔ Updated lock file
...
Created project "my-data-project"
```

The project directory is `~/nebi-projects/<name>` unless `--path` names another, or `NEBI_PROJECTS_DIR` is set. `--install` also installs the environment.

## Start From an Existing pixi.toml

To make a project from a `pixi.toml` you already have, pass it with `--from-file`:

```bash
nebi project create existing-pixi-project -d "First version" --from-file ./pixi.toml
```

The file is copied into the new project directory, where it is solved again. The directory must not already hold a `pixi.toml`.

## Adopt an Existing pixi Project

A directory that already is a pixi project, with a `pixi.toml` and a `pixi.lock`, becomes a Nebi project in place with `--adopt`:

```bash
nebi project create my-analysis -d "First version" --adopt ./my-analysis
```

```text title="Output"
Adopted ./my-analysis as project "my-analysis"
Created project "my-analysis"
```

Nebi checks that `pixi.lock` matches `pixi.toml` and records both, as they are, as the project's first version. Nothing in the directory is changed and nothing is solved again. A directory with no `pixi.lock`, or one that does not match, is refused: run `pixi lock` or `pixi install` there first. `--install` also installs the environment.

After adopting, Nebi owns the directory: `nebi project delete --delete-files` removes it with everything in it, your own files included.

## List Your Projects

```bash
nebi project list
```

```text title="Output (trimmed)"
NAME             STATE          INSTALLED_VERSION  INSTALL_LATEST  SERVER  SERVER_PROJECT  ID                                    PATH
my-analysis      not_installed  -                  -               -       -               8f53c1fd-0a6e-4965-8d40-6d743afbd11e  ~/my-analysis
my-data-project  not_installed  -                  -               -       -               48f17a68-966f-41af-95c9-f72bd9a4ac05  ~/nebi-projects/my-data-project
```

`nebi project show <name>` shows the details of one, its directory included.

## Use a Project's Environment

A project is a Pixi workspace, so use Pixi in its directory. `nebi project show` prints where it is:

```bash
nebi project show my-data-project
cd ~/nebi-projects/my-data-project
pixi shell
pixi run python my_script.py
```

`nebi project install my-data-project` installs the version installed last, or the latest, into that directory. `--version` names another, and `nebi project uninstall` removes the environment.

## Record a New Version

After you change the project with Pixi, record the result as a new version. `-m` describes the new version and is required. Run in the project's directory, the command needs no project name:

```bash
cd ~/nebi-projects/my-data-project
pixi add pandas
nebi project version create -m "Add pandas" --tag v2
nebi project version list
```

```text title="Output"
Recorded the files in ~/nebi-projects/my-data-project as version a5e5e3b of project "my-data-project"
DESCRIPTION       TAGS       VERSION  ORIGIN    AUTHOR  CREATED              INSTALLED
Add pandas        latest,v2  a5e5e3b  resolved  me      2026-12-15 13:04:47
Python and numpy  v1         0bcc438  created   me      2026-12-15 13:04:45
```

`nebi project version show <version> --manifest` prints the `pixi.toml` of a version, and `--lock` its `pixi.lock`. `nebi project tags` lists the tags and the version each is on, and `nebi project version tag` adds and removes them.

## Compare Versions

`nebi project version compare <base> <to>` shows what `<to>` has that `<base>` does not: the packages `pixi.toml` asks for, then the packages `pixi.lock` pins, for each platform. Nothing is solved or downloaded.

```bash
nebi project version compare v1 v2
```

```text title="Output"
Base: 0bcc438f72c51c4fa1eca411c998eebf19026590e1efa718c45c835478da9e3f
To:   a5e5e3bacf656574a85309e6896041773149c84bd3b39f2d656095f20658df8d

Requested packages: 1 added, 0 removed, 0 changed, 2 unchanged
CHANGE  PACKAGE  KIND   BASE  TO
added   pandas   conda  -     >=3.1.2,<4

Resolved packages:
default on linux-64: 3 added, 0 removed, 0 changed, 29 unchanged; download size +16.8 MiB
CHANGE  NAME             KIND   BASE  TO
added   pandas           conda  -     3.1.2 np2py315h105398f_1
added   python-dateutil  conda  -     4.0.0 pyh5ded981_0
added   python-tzdata    conda  -     2026.6 pyh5ded981_0
default on osx-arm64: 3 added, 0 removed, 0 changed, 27 unchanged; download size +15.8 MiB
...
```

`--requested` prints the first part only, `--platform linux-64` keeps one platform of the second, and `--json` prints the comparison as JSON. Outside the project's directory, name the project first: `nebi project version compare my-data-project v1 latest`.

## Make an Older Version the Latest Again

Versions are never changed. To go back to an older one, create a new version from it, which becomes the latest:

```bash
nebi project version create my-data-project --from v1 -m "Back to v1" --install
```

```text title="Output"
Created version 5ce011f of project "my-data-project", a copy of version 0bcc438
Installing version 5ce011f of project "my-data-project" in ~/nebi-projects/my-data-project
✔ The default environment has been installed.
Installed version 5ce011f of project "my-data-project"
```

## Publish to an OCI Registry

`nebi publish` publishes a recorded version of a project, its `pixi.toml` and `pixi.lock`, to an OCI registry. Add a registry first (see [Registry Setup](/registry-setup/)), then:

```bash
nebi publish my-data-project --registry my-registry --tag v1
```

```text title="Output (trimmed)"
Publishing version 5ce011f of project "my-data-project" to my-registry
...
Published version 5ce011f of project "my-data-project"
```

Without `--version`, the latest version is published, and without `--tag` the tag is the short version ID. Changes on disk that are in no version are not published. `nebi project publications` lists where the versions are published, and `nebi unpublish` deletes a published version from a registry.

## Import from an OCI Registry

`nebi import` reads a bundle from an OCI registry and makes it a new project, whose first version is the bundle's `pixi.toml` and `pixi.lock`:

```bash
nebi import ghcr.io/myorg/data-science:v1.0 --name data-science
```

`--name` is required. `--path` sets the project directory, which must not already hold a `pixi.toml` or a `pixi.lock`, and `--install` also installs the environment. The saved registry whose host matches the reference supplies the credentials; with none, the bundle is read anonymously.

## Background Jobs

Creating, installing, publishing and importing run as jobs. A command waits for its job and prints its progress. While the desktop app or `nebi-web` runs, the jobs run in the app, and `nebi job list` lists them, newest first (`--sort oldest` for the other order). `nebi job logs <id>` prints the log of one, and `nebi job cancel <id>` cancels it.

## Delete a Project

```bash
# Forget the project and leave its files in place
nebi project delete data-science

# Also remove the project directory with everything in it
nebi project delete data-science --delete-files
```

`--delete-files` asks before it removes the directory; in a script, add `--force`. A project whose versions were pushed to a server is not deleted from the server.
