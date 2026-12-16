---
title: "Quick Start"
---

Nebi lets you version your software environments the same way git versions your code, and Nebi server lets you share and manage these versioned environments in your team. In this guide, you will create a project, record two versions, compare what changed, and share them through a server.

## Prerequisites

- [Nebi CLI installed](/installation/)
- [Pixi](https://pixi.sh) installed
- A running Nebi server (see [Server Setup](/server-setup/)) for the last steps

## Create a Project

`nebi project create` writes a `pixi.toml`, solves it with Pixi and records the result as the project's first version, described by `-d` and here tagged `v1.0`. List the platforms your team works on:

```bash
nebi project create my-project -d "Python and numpy" --platform linux-64 --platform osx-arm64 --channel conda-forge --package python --package numpy --tag v1.0
```

The project directory is `~/nebi-projects/my-project`. It holds two files:

```text
my-project/
├── pixi.toml   # environment spec (dependencies, tasks, platforms)
└── pixi.lock   # exact version pins for reproducibility
```

## Make Changes and Record a Version

To see how versioning helps, you need at least two versions to compare. Add a package with Pixi in the project directory, and record the result, described by `-m`:

```bash
cd ~/nebi-projects/my-project
pixi add pandas
nebi project version create -m "Add pandas" --tag v2.0
nebi project version list
```

```text title="Output"
Recorded the files in ~/nebi-projects/my-project as version da298d7 of project "my-project"
DESCRIPTION       TAGS         VERSION  ORIGIN    AUTHOR  CREATED              INSTALLED
Add pandas        latest,v2.0  da298d7  resolved  me      2026-12-15 13:05:21
Python and numpy  v1.0         1dee3b1  created   me      2026-12-15 13:05:20
```

## Compare Versions

`nebi project version compare` shows what the second version has that the first does not: what `pixi.toml` asks for, then what `pixi.lock` pins, for each platform:

```bash
nebi project version compare v1.0 v2.0
```

```text title="Output (trimmed)"
Base: 1dee3b1b66aabd56fc1983ac9fea181023589837a216e7248c0e82e8670d64b4
To:   da298d7f05053db77d11a155d48ad4619f75f83c3c3a52356418c08e2655bfac

Requested packages: 1 added, 0 removed, 0 changed, 2 unchanged
CHANGE  PACKAGE  KIND   BASE  TO
added   pandas   conda  -     >=3.1.2,<4

Resolved packages:
default on linux-64: 3 added, 0 removed, 0 changed, 29 unchanged; download size +16.8 MiB
CHANGE  NAME             KIND   BASE  TO
added   pandas           conda  -     3.1.2 np2py315h105398f_1
added   python-dateutil  conda  -     4.0.0 pyh5ded981_0
added   python-tzdata    conda  -     2026.6 pyh5ded981_0
...
```

## Push to the Server

Just like `git push` sends your commits to a git server, `nebi push` sends your versions to a Nebi server. Connect to the server once, then push:

```bash
nebi server connect https://nebi.example.com
nebi push my-project
```

On a local development server (`auth.type: dummy`), connect with a username instead: `nebi server connect http://localhost:8460 --user alice`.

The first push creates the project on the server. Its versions and tags are there now.

## Share It and Import It on Another Machine

Give a teammate a role on the server project, here Can view. The server knows a user once they have connected to it, so Bob runs `nebi server connect` first:

```bash
nebi server project access set my-project bob view
```

Bob then imports it as a project of his own, and installs it:

```bash
nebi server project list --refresh
nebi import --from-server my-project --install
```

```text title="Output (trimmed)"
Importing server project my-project (2 versions, with its latest version in the directory) as project "my-project" at ~/nebi-projects/my-project
...
linked to project my-project with 2 versions, 2 tags and 0 publication records
✔ The default environment has been installed.
Imported and installed project "my-project" at ~/nebi-projects/my-project
```

Later, `nebi pull` fetches the versions pushed since, and `nebi project install` installs one.

## Next Steps

- [Local CLI Workflows](/cli-local/): versions, registries, and projects without a server
- [Team CLI Workflows](/cli-team/): push, pull, rebase and sharing
- [Version Rollback](/examples/version-rollback/): find the version that broke a task and make an older one the latest again
- [Registry Setup](/registry-setup/): configure GHCR, Quay.io, or Docker Hub for publishing
