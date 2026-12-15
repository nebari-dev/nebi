---
title: "Quick Start"
---

Nebi lets you version your software environments the same way git versions your code, and Nebi server lets you share and manage these versioned environments in your team. In this guide, you will create a project, record two versions, compare what changed, and share them through a server.

## Prerequisites

- [Nebi CLI installed](/installation/)
- [Pixi](https://pixi.sh) installed
- A running Nebi server (see [Server Setup](/server-setup/)) for the last steps

## Create a Project

`nebi project create` writes a `pixi.toml`, solves it with Pixi and records the result as the project's first version, here tagged `v1.0`:

```bash
nebi project create my-project -d "Python and numpy" --platform linux-64 --channel conda-forge --package python --package numpy --tag v1.0
```

The project directory is `~/nebi-projects/my-project`. It holds two files:

```text
my-project/
├── pixi.toml   # environment spec (dependencies, tasks, platforms)
└── pixi.lock   # exact version pins for reproducibility
```

## Make Changes and Record a Version

To see how versioning helps, you need at least two versions to compare. Add a package with Pixi in the project directory, and record the result:

```bash
cd ~/nebi-projects/my-project
pixi add pandas
nebi project version create -m "Add pandas" --tag v2.0
```

`nebi project version list` lists both versions, newest first.

## Compare Versions

Print the `pixi.toml` of each version and compare them:

```bash
diff <(nebi project version show v1.0 --manifest) <(nebi project version show v2.0 --manifest)
```

## Push to the Server

Just like `git push` sends your commits to a git server, `nebi push` sends your versions to a Nebi server. Connect to the server once, then push:

```bash
nebi server connect http://localhost:8460
nebi push my-project
```

The first push creates the project on the server. Its versions and tags are there now.

## Import It on Another Machine

Anyone on your team who can view the project imports it as a project of their own, and installs it:

```bash
nebi server project list
nebi import --from-server my-project --install
```

Later, `nebi pull` fetches the versions pushed since, and `nebi project install` installs one.

## Next Steps

- [Local CLI Workflows](/cli-local/): versions, registries, and projects without a server
- [Version Rollback](/examples/version-rollback/): find the version that broke a task and make an older one the latest again
- [Registry Setup](/registry-setup/): configure GHCR, Quay.io, or Docker Hub for publishing
