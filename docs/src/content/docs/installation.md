---
title: "Installation"
---

## Prerequisite

Nebi manages Pixi workspaces, install Pixi first:

```bash
curl -fsSL https://pixi.sh/install.sh | bash
```

See the [Pixi installation docs](https://pixi.sh) for more options.

## Recommended: Install with Pixi

Install the recommended `nebi` package with [pixi global install](https://pixi.prefix.dev/latest/reference/cli/pixi/global/install/#pixi-global-install). The package installs the `nebi` CLI command and the desktop app:

```bash
pixi global install nebi
```

If you only need one part, install the underlying package directly. The CLI-only package is named `nebi-cli`, but the command it installs is still `nebi`:

```bash
pixi global install nebi-cli
pixi global install nebi-desktop
```

## Installation script

The installer verifies release checksums and Sigstore signatures before
extracting artifacts. Install `cosign` first from the
[Sigstore installation docs](https://docs.sigstore.dev/cosign/system_config/installation/).

### Linux & MacOS

This installs the latest `nebi`, `nebi-server`, and `nebi-web` release binaries to `~/.local/bin`, plus the desktop app:

```bash
curl -fsSL https://nebi.nebari.dev/install.sh | sh -s -- --desktop
```

Make sure it's on your `PATH`:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

**Advanced options**:

* `--version <ver>`: Install specific version (e.g. v0.5.0)
* `--install-dir <path>`: Set install directory (default: `~/.local/bin`)
* `--desktop`: Install the desktop app
* `-h`, `--help`: Show the help message

### Windows (Powershell)

```powershell
irm https://nebi.nebari.dev/install.ps1 | iex
```

**Advanced options**:

* `-Version <ver>`: Install specific version (e.g. v0.5.0)
* `-InstallDir <path>`: Set install directory (default: `$env:LOCALAPPDATA\nebi`)
* `-Desktop`: Install the desktop app

## Install with conda

The same packages are distributed on conda-forge. The `nebi` package installs the `nebi` CLI command and the desktop app:

```bash
conda install conda-forge::nebi
```

## Check the installation

```bash
nebi version
```

It prints the release's version and git commit, such as `nebi version v0.16-60-g42ead03a (commit 42ead03a)` for a build from source.

## Shell completion

`nebi completion <shell>` prints a script that completes command and flag names, for bash, zsh, fish or powershell. `nebi completion <shell> --help` says how to load it, for example:

```bash
# bash, for the current shell
source <(nebi completion bash)
```

## Coming from an older nebi

The `nebi` command was rewritten: it now works on the same projects as the desktop app and `nebi-web`, and several commands changed (see the [CLI reference](/cli-reference/)). It does not read the projects, server credentials or settings of the older CLI: create or import your projects again, and connect to your server with `nebi server connect`. The older CLI's `nebi.db` in the data directory is left in place and no longer used. `NEBI_AUTH_TOKEN` and `NEBI_REMOTE_URL` are not read: in automation, use `nebi server connect <url> --token-stdin`.

| Older command | Now |
| --- | --- |
| `nebi init` | `nebi project create <name> -d <text> --adopt <directory>` |
| `nebi run`, `nebi shell` | `pixi run` and `pixi shell` in the project's directory, which `nebi project show` prints |
| `nebi diff` | `nebi project version compare`, which compares two versions of a project |
| `nebi info` | `nebi version` and `nebi server status` |
| `nebi login <url>`, `nebi logout` | `nebi server connect <url>`, `nebi server disconnect` |
| `nebi project list -r` | `nebi server project list` |
| `nebi project remove` | `nebi project delete` |
| `nebi project version rollback` | `nebi project version create --from <version>` |
| `nebi registry set-default` | Gone: `nebi publish` names its registries with `--registry` |
| `nebi project prune` | Gone |

`nebi status`, `push`, `pull`, `import`, `publish`, `completion` and `version`, and the `nebi project` and `nebi registry` commands of the same names, are still there, some with other flags.

## Install from source

For certain cases like development or testing, you can install Nebi from source.

Prerequisites: Go 1.26+ and Node.js 22 (22.22.2 or newer), 24 (24.15 or newer) or 26+

From a source checkout (prefer a released tag or audited commit):

```bash
make build
```

This builds `bin/nebi`, `bin/nebi-server`, and `bin/nebi-web`.

### Build Docker images locally

The Dockerfile uses explicit targets for each image. Pass `--target` to choose which binary goes into the final image:

```bash
# Team server image
docker build --target nebi-server -t nebi:local .

# Local web image
docker build --target nebi-web -t nebi-web:local .
```

The image tag (`-t`) only names the image. It does not choose the Dockerfile target.

From a source checkout, build the desktop app with Wails because it packages a native app wrapper:

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.12.0
make build-desktop
```

Desktop source builds also require Node.js 22 (22.22.2 or newer), 24 (24.15 or newer) or 26+. On Linux, install GTK/WebKit dependencies first; see the [desktop app section in the contributing guide](https://github.com/nebari-dev/nebi/blob/main/CONTRIBUTING.md#desktop-app).
