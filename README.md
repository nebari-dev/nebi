# Nebi

<div align="center">
  <img src="assets/nebi-icon-solid.svg" alt="Nebi" width="200"/>
</div>

<p align="center">
  Environment management for teams
</p>

<p align="center">
  <a href="https://github.com/nebari-dev/nebi/actions/workflows/ci.yml">
    <img src="https://github.com/nebari-dev/nebi/actions/workflows/ci.yml/badge.svg" alt="CI">
  </a>
  <a href="https://github.com/nebari-dev/nebi/blob/main/LICENSE">
    <img src="https://img.shields.io/github/license/nebari-dev/nebi" alt="License">
  </a>
  <a href="https://github.com/nebari-dev/nebi/releases">
    <img src="https://img.shields.io/github/v/release/nebari-dev/nebi?include_prereleases" alt="Release">
  </a>
  <a href="https://github.com/nebari-dev/nebi/issues">
    <img src="https://img.shields.io/github/issues/nebari-dev/nebi" alt="Issues">
  </a>
  <a href="https://github.com/nebari-dev/nebi/pulls">
    <img src="https://img.shields.io/github/issues-pr/nebari-dev/nebi" alt="Pull Requests">
  </a>
</p>

---

> **⚠️ Alpha Software**: Nebi is currently in alpha. APIs, UI, CLI and available features may change without notice. Not recommended for production use.

![A project in the Nebi client UI](docs/public/img/ui-project-page.png)

## What is Nebi?

If your Python projects need compiled libraries like GDAL or CUDA, you know `pip install` often isn't enough. [Pixi](https://pixi.sh) solves that by managing both Python packages and system libraries in one lockfile.

Nebi builds on Pixi to add what teams need: version history, rollback, sharing environments through registries, and access control over who can change production dependencies.

**Key features:**

- Install system libraries alongside Python packages (via Pixi)
- Record versions of an environment, and compare any two of them
- Push and pull the versions of an environment across machines through a Nebi server
- Share environments through OCI registries (Quay.io, GHCR, etc.)
- Roll back when a dependency update breaks your workflow
- Control who can change a shared environment with the roles Owner, Can edit and Can view
- One list of projects in the CLI, the desktop app and the local web app

## Quick Start

### Install

Pixi is a required Nebi dependency. If not already installed, install pixi as described in the [pixi docs](https://pixi.prefix.dev/latest/installation/). Then install the recommended `nebi` package with pixi. The package installs the `nebi` CLI command and the desktop app:

```sh
# Installs the `nebi` CLI command and the desktop app
pixi global install nebi
```

If you only need one part, install the underlying package directly. The CLI-only package is named `nebi-cli`, but the command it installs is still `nebi`:

```sh
# CLI only
pixi global install nebi-cli

# Desktop app only
pixi global install nebi-desktop
```

> TODO for the split-binary release: publish/verify Pixi packages for `nebi-server` and `nebi-web` before documenting them as installable with Pixi (https://github.com/nebari-dev/nebi/issues/749).

[Alternative installation methods](#alternative-installation-methods) are also available.

### CLI Quick Start

#### Set up

The `nebi` CLI works on the same projects as the desktop app and the local web app, `nebi-web`, which serves the client UI on `127.0.0.1:8460` and prints a one-time sign-in URL to open in your browser. Until `nebi-web` has its own Pixi package, install it with the shell script below or build it from source.

To push and pull versions, the CLI needs a Nebi server (`nebi-server`, see [Server Setup](https://nebi.nebari.dev/server-setup/)). `nebi-web` is not one: it serves only the local client API. Connect to your server:

```bash
nebi server connect https://nebi.example.com
```

#### Create a project and push its versions

Make a project of a pixi project you already have, in place, with its first version tagged `v1.0`:

```bash
nebi project create myproject -d "First version" --adopt ./my-project --tag v1.0
```

Or create a new one from a `pixi.toml` with `--from-file ./pixi.toml`, or from `--platform`, `--channel` and `--package`.

Push its versions to the server:

```bash
nebi push myproject
```

After a change made with `pixi` in the project directory, record it as a new version, see what changed, and push again:

```bash
nebi project version create myproject -m "Pinned numpy" --tag v1.1
nebi project version compare myproject v1.0 v1.1
nebi push myproject
```

Give a teammate a role on the server project:

```bash
nebi server project access set myproject bob edit
```

#### Import on another machine

On another machine, your teammate imports the project from the server, and installs it:

```bash
nebi import --from-server myproject --install
```

See where it is relative to the server with `nebi status`:

```bash
nebi status myproject
```

## Documentation

- [Local CLI Workflows](https://nebi.nebari.dev/cli-local/): projects, versions and registries on your machine
- [Team CLI Workflows](https://nebi.nebari.dev/cli-team/): push, pull, rebase and sharing with a Nebi server
- [CLI Reference](https://nebi.nebari.dev/cli-reference/): every command and flag, generated from the CLI with `make docs-cli`
- [Nebi UI](https://nebi.nebari.dev/ui/): the client UI of the desktop app and `nebi-web`, and the server UI
- [Embedding Nebi](https://nebi.nebari.dev/embedding/): `nebi-web` inside another web application, such as JupyterLab
- [Server Setup](https://nebi.nebari.dev/server-setup/): configuration and environment variables
- [Nebi Components](https://nebi.nebari.dev/nebi-components/): how the CLI, server, and OCI registries fit together

The server's OpenAPI spec is available at `/api/v1/openapi.yaml` on any running Nebi server (e.g. `http://localhost:8460/api/v1/openapi.yaml`).

## Alternative Installation Methods

### Shell Script

The shell installers verify release checksums and Sigstore signatures before
extracting artifacts. Install `cosign` first from the
[Sigstore installation docs](https://docs.sigstore.dev/cosign/system_config/installation/).

**Linux / macOS:**
```sh
curl -fsSL https://nebi.nebari.dev/install.sh | sh
```

**Windows (PowerShell):**
```powershell
irm https://nebi.nebari.dev/install.ps1 | iex
```

See `install.sh --help` for advanced options (`--version`, `--install-dir`, `--desktop`).

### GitHub Releases

Download pre-built binaries from the [releases page](https://github.com/nebari-dev/nebi/releases).

### Build from Source

From a source checkout (prefer a released tag or audited commit):

```sh
make build
```

This builds `bin/nebi`, `bin/nebi-server`, and `bin/nebi-web`. Requires Go 1.26+ and Node.js 22 (22.22.2 or newer), 24 (24.15 or newer) or 26+.

### Build Docker Images Locally

The Dockerfile uses explicit targets for each image. Pass `--target` to choose which binary goes into the final image:

```sh
# Team server image
docker build --target nebi-server -t nebi:local .

# Local web image
docker build --target nebi-web -t nebi-web:local .
```

The image tag (`-t`) only names the image. It does not choose the Dockerfile target.

From a source checkout, build the desktop app with Wails because it packages the native app wrapper:

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.12.0
make build-desktop
```

Desktop source builds also require Node.js 22 (22.22.2 or newer), 24 (24.15 or newer) or 26+. On Linux, install GTK/WebKit dependencies first as described in [CONTRIBUTING.md](CONTRIBUTING.md#desktop-app).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup, build instructions, and project structure.
