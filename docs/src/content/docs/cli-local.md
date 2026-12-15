---
title: "Local CLI Workflows"
---

Nebi keeps versions of Pixi workspaces on your machine, and publishes them to OCI registries. This guide covers the workflows that need no server.

> **Note:** Nebi currently only supports `pixi.toml` manifests. Pixi projects using `pyproject.toml` (with `[tool.pixi.*]` tables) are not yet supported.

## Create a Project

A Nebi project is a directory with a `pixi.toml` and a `pixi.lock`, and the versions Nebi recorded of them. `nebi project create` writes a new `pixi.toml`, solves it with `pixi lock`, and records the result as the project's first version:

```bash
nebi project create my-data-project -d "Python and numpy" --platform linux-64 --channel conda-forge --package python --package numpy --tag v1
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

Nebi checks that `pixi.lock` matches `pixi.toml` and records both, as they are, as the project's first version. Nothing in the directory is changed and nothing is solved again. A directory with no `pixi.lock`, or one that does not match, is refused: run `pixi lock` or `pixi install` there first. `--install` also installs the environment.

After adopting, Nebi owns the directory: `nebi project delete --delete-files` removes it with everything in it, your own files included.

## List Your Projects

```bash
nebi project list
```

The list shows each project's state and directory. `nebi project show <name>` shows the details of one.

## Use a Project's Environment

A project is a Pixi workspace, so use Pixi in its directory. `nebi project show` prints where it is:

```bash
nebi project show my-data-project
cd ~/nebi-projects/my-data-project
pixi shell
pixi run python my_script.py
```

`nebi project install my-data-project` installs the version installed last, or the latest, into that directory.

## Record a New Version

After you change the project with Pixi, record the result as a new version:

```bash
cd ~/nebi-projects/my-data-project
pixi add pandas
nebi project version create -m "Add pandas" --tag v2
```

`nebi project version list` lists the versions, newest first, and `nebi project version show <version> --manifest` prints the `pixi.toml` of one. To make an older version the latest again, create a new version from it:

```bash
nebi project version create my-data-project --from v1 -m "Back to v1" --install
```

## Publish to an OCI Registry

`nebi publish` publishes a recorded version of a project, its `pixi.toml` and `pixi.lock`, to an OCI registry. Add a registry first (see [Registry Setup](/registry-setup/)), then:

```bash
nebi publish my-data-project --registry my-registry --tag v1
```

Without `--version`, the latest version is published. Changes on disk that are in no version are not published. `nebi project publications` lists where the versions are published, and `nebi unpublish` deletes a published version from a registry.

## Import from an OCI Registry

`nebi import` reads a bundle from an OCI registry and makes it a new project, whose first version is the bundle's `pixi.toml` and `pixi.lock`:

```bash
nebi import quay.io/nebari/data-science:v1.0 --name data-science
```

`--name` is required. `--path` sets the project directory, which must not already hold a `pixi.toml` or a `pixi.lock`, and `--install` also installs the environment.

## Delete a Project

```bash
# Forget the project and leave its files in place
nebi project delete data-science

# Also remove the project directory with everything in it
nebi project delete data-science --delete-files
```

A project that was pushed to a server is not deleted from the server.
