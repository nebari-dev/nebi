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

![Nebi Demo](https://raw.githubusercontent.com/nebari-dev/nebi-video-demo-automation/25e0139cf70cc0e9f8a2cf938fddd85ecd83adee/assets/demo.gif)

![Nebi CLI Demo](assets/nebi-demo.gif)

## What is Nebi?

If your Python projects need compiled libraries like GDAL or CUDA, you know `pip install` often isn't enough. [Pixi](https://pixi.sh) solves that by managing both Python packages and system libraries in one lockfile.

Nebi builds on Pixi to add what teams need: version history, rollback, sharing environments through registries, and access control over who can change production dependencies.

**Key features:**

- Install system libraries alongside Python packages (via Pixi)
- Push, pull, and diff versioned environments across machines
- Share environments through OCI registries (Quay.io, GHCR, etc.)
- Roll back when a dependency update breaks your workflow
- Control who can modify shared environments with role-based access
- Activate any project by name from any directory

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

> TODO for the split-binary release: publish/verify Pixi packages for `nebi-server` and `nebi-web` before documenting them as installable with Pixi.

[Alternative installation methods](#alternative-installation-methods) are also available.

### CLI Quick Start

#### Set up

Start a local Nebi web app:

```bash
nebi-web
```

This serves the local web UI and API on `127.0.0.1:8460` and prints a one-time sign-in URL (`http://127.0.0.1:8460/?token=…`) to open in your browser.

Until `nebi-web` has its own Pixi package, install it with the shell script below or build it from source.

The `nebi` CLI works on the same projects as the web and desktop app. To push and pull environments, it needs a Nebi server (`nebi-server`, see [Server Setup](https://nebi.nebari.dev/docs/server-setup)). `nebi-web` is not one: it serves only the local client API. In a new terminal, connect to your server:

```bash
nebi server connect https://nebi.example.com
```

#### Create and push your environment

Create a project from your `pixi.toml`, with its first version tagged `v1.0`:

```bash
nebi project create myproject -d "First version" --from-file ./my-project/pixi.toml --tag v1.0
```

Push its versions to the server:

```bash
nebi push myproject
```

After a change made with `pixi` in the project directory, record it as a new version and push again:

```bash
nebi project version create myproject -m "Pinned numpy" --tag v1.1
nebi push myproject
```

#### Import on another machine

Import the project from the server on another machine, and install it:

```bash
nebi import --from-server myproject --install
```

See where it is relative to the server with `nebi status`:

```bash
nebi status myproject
```

## Documentation

- [CLI Guide](https://nebi.nebari.dev/docs/cli-guide) - Full CLI usage and workflows
- [CLI Reference](https://nebi.nebari.dev/docs/cli-reference) - All commands and flags
- [Server Setup](https://nebi.nebari.dev/docs/server-setup) - Configuration and environment variables
- [Architecture](https://nebi.nebari.dev/docs/architecture) - How the CLI, server, and OCI registries fit together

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

This builds `bin/nebi`, `bin/nebi-server`, and `bin/nebi-web`. Requires Go 1.25+ and Node.js 20+.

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

Desktop source builds also require Node.js 20+. On Linux, install GTK/WebKit dependencies first as described in [CONTRIBUTING.md](CONTRIBUTING.md#desktop-app).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for development setup, build instructions, and project structure.
