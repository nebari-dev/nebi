---
title: "Pixi Basics"
---

Nebi manages environments built with [Pixi](https://pixi.sh), a cross-platform package manager built on the conda ecosystem. This page covers the Pixi commands you'll use most often when working with Nebi projects.

> If you're already comfortable with Pixi, you can skip ahead to the CLI Guides: [CLI Local](/cli-local/) and [CLI Team](/cli-team/).

## Install Pixi

```bash
curl -fsSL https://pixi.sh/install.sh | bash
```

See the [Pixi installation docs](https://pixi.sh) for more options.

## Activate a Shell

Open an interactive shell with the workspace environment activated:

```bash
pixi shell
```

## Add Dependencies

Use `pixi add` to add packages to your workspace. This updates `pixi.toml` and `pixi.lock` automatically:

```bash
# Add a conda package
pixi add numpy

# Add a specific version
pixi add "python=3.12.*"

# Add a PyPI package
pixi add --pypi flask

# Add a PyPI package with extras and version pin
pixi add --pypi "flask[async]==3.1.0"
```

## Remove Dependencies

```bash
pixi remove numpy
```

This removes the package from `pixi.toml` and updates `pixi.lock`.

## Install the Environment

After editing `pixi.toml` by hand, run:

```bash
pixi install
```

This resolves dependencies and installs all packages defined in the workspace.

`nebi pull` changes no file in the project directory, so `pixi install` after a pull installs the files that were already there. To install a version you pulled, use nebi, which writes that version's `pixi.toml` and `pixi.lock` and runs `pixi install`:

```bash
nebi project install my-project --version latest
```

## List Installed Packages

View all packages installed in the current workspace:

```bash
pixi list
```

## Run Commands and Tasks

Run a command or a task defined in `pixi.toml` inside the workspace environment:

```bash
# Run a defined task
pixi run test

# Run an arbitrary command
pixi run python my_script.py
```

## Typical Nebi + Pixi Workflow

Here's how Pixi commands fit into a typical Nebi workflow:

```bash
# 1. Create a new project, in ~/nebi-projects/my-project
nebi project create my-project -d "Python" --platform linux-64 --channel conda-forge --package python
cd ~/nebi-projects/my-project

# 2. Activate the environment
pixi shell

# 3. Add dependencies
pixi add numpy pandas matplotlib

# 4. Record the change as a new version
nebi project version create -m "Add numpy, pandas and matplotlib"

# 5. Push the project's versions to your team's server
nebi push my-project
```

## Learn More

For the full Pixi documentation, visit [pixi.sh](https://pixi.sh).
