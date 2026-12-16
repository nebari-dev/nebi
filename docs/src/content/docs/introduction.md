---
title: "What is Nebi?"
---

Nebi is a multi-user environment management tool. Think of it as git for environments: you can push, pull, compare, and roll back, with access control built in.

## The Problem

If you use pip or uv, you might run into this: your project needs GDAL, CUDA, or another compiled C/C++ library, and `pip install` fails because the system dependency isn't there.

```text
× Failed to build `gdal==3.12.2`
╰─▶ gdal_config_error: No such file or directory: 'gdal-config'
    Could not find gdal-config. Make sure you have installed
    the GDAL native library and development headers.
```

These are system-level dependencies that pip and uv cannot install. Fixing this means falling back to your OS package manager, matching exact versions, and repeating the process on every machine.

**[Pixi](https://pixi.sh)** solves the dependency problem by managing both Python packages (from PyPI) and compiled system libraries (from conda-forge) in a single lockfile, so `pixi add gdal` just works across platforms.

But pixi wasn't designed for **team environment management**:

- **No dedicated version history:** Pixi overwrites the lockfile on every change, so tracking, diffing, or rolling back requires a separate version control system like git.
- **No publish and distribution system:** Environment specifications and lockfiles live inside project directories, shared only through the project repository. There is no built-in way to publish or distribute environments independently.
- **No governance:** Anyone who can edit `pixi.toml` can change the environment, with no approval workflows or access control beyond the project repository level permissions.

Nebi builds on Pixi to fill these gaps.

## Why Nebi?

Since nebi builds on pixi, you get all of pixi's features plus team collaboration on top.

### Install system libraries alongside Python packages (with Pixi)

Nebi tracks the pixi.toml and lockfile, so you can use pixi directly to install packages. `pixi add gdal` installs both the Python bindings and the compiled C/C++ library. No separate `apt-get` or `brew` steps needed:

```bash
pixi add gdal geopandas lightgbm
pixi add --pypi scikit-learn
```

### Reproducible environments with lockfiles (with Pixi)

Without a lockfile, the same install can produce different environments on different machines or at different times. Pixi solves this by generating a lockfile on every `pixi add`, pinning every transitive dependency to an exact version and hash:

```bash
pixi add geopandas gdal lightgbm
```

This generates `pixi.toml` and `pixi.lock`, which together pin every transitive dependency to an exact version, hash, and download URL.

Once you commit both files to version control, a teammate can pull and recreate the exact same environment:

```bash
# Pull the latest pixi.toml and pixi.lock
git pull

# Recreate the exact same environment
pixi install
```

### Built-in task runner (with Pixi)

Data science projects involve commands that are hard to remember, like `python src/train.py --config configs/experiment_3.yaml --epochs 100`.

Pixi has a built-in task runner that stores these commands alongside your dependencies, so anyone on the team can run them without memorizing the details:

```bash
# Define tasks
pixi task add train "python src/train.py"
pixi task add test "pytest tests/"

# Run by name
pixi run train
```

### Version and roll back environments

When a dependency update breaks your pipeline, you need to know exactly what changed. Diffing a 500-line lockfile in git history isn't practical.

Nebi records versions of your environment, shows what each one holds, and makes an older one the latest again when an update breaks your workflow:

```bash
# Make a project of your pixi.toml; its first version is tagged v1.0
nebi project create geo-ml -d "First version" --from-file ./pixi.toml --tag v1.0

# Later, after adding packages with pixi...
nebi project version create geo-ml -m "Add rasterio" --tag v2.0
nebi project version list geo-ml

# What changed between the two?
nebi project version compare geo-ml v1.0 v2.0

# Something broke? Make v1.0 the latest again and install it.
nebi project version create geo-ml --from v1.0 -m "Back to v1.0" --install
```

### Share environments across your team

Nebi publishes the versions of an environment to an OCI registry (the same standard behind Docker Hub), or pushes them to a Nebi server. Anyone on your team can import and reproduce your setup from anywhere:

```bash
# Publish to an OCI registry
nebi publish my-project --registry quay --tag v1.0.0

# A colleague on another machine:
nebi import quay.io/nebari/my-project:v1.0.0 --name my-project --install
```

### Control who can modify production dependencies

OIDC authentication and three roles on each server project, Owner, Can edit and Can view, given to users or groups, decide who can push and pull the versions of an environment, or share it. The server records who pushed each version, and when.

### One list of projects, in the CLI and the app

The `nebi` CLI, the desktop app and `nebi-web` share one list of projects on your machine: a project created in one is there in the others. Each project is a Pixi workspace in a directory of its own, so you work in it with Pixi:

```bash
nebi project show geo-ml   # prints the project's directory
cd ~/nebi-projects/geo-ml
pixi shell
```

## How Does It Compare?

| Feature | uv | conda | pixi | nebi |
| --- | --- | --- | --- | --- |
| Compiled system libraries (GDAL, CUDA) | No | Yes | Yes | Yes |
| Lockfiles with exact versions | Yes | No | Yes | Yes |
| Fast dependency resolution | Yes | No | Yes | Yes |
| PyPI + conda-forge in one tool | No | Limited | Yes | Yes |
| Environment versioning and comparison | No | No | No | Yes |
| Team sharing via registries | No | No | No | Yes |
| Role-based access control | No | No | No | Yes |

## Next Steps

- [Installation](/installation/): Install nebi and set up your first project
- [Nebi Components](/nebi-components/): How the CLI, server, and OCI registries fit together
