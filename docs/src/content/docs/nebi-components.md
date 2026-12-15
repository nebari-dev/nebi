---
title: "Nebi components"
---

It has four executables: **nebi**, **nebi-server**, **nebi-web**, and **nebi-desktop**. They share the same core libraries but serve different use cases.

## System overview

<img src="/img/context-diagram.svg" alt="Nebi System Context diagram" style="max-width: 100%; height: auto;" />

## CLI

`nebi` is the command-line client for managing Pixi workspaces on your local machines, both for [solo use](/cli-local/) and for [team workflows](/cli-team/) backed by a Nebi server. Its source entry point lives in `cmd/nebi-cli`, and every command is documented in the [CLI reference](/cli-reference/).

- **Same projects as the app**: the CLI, `nebi-web` and the desktop app share one data directory, and with it the projects, registries and server connection. While the app runs, a command sends its work to the app
- **Versions**: record a project's `pixi.toml` and `pixi.lock` as versions, tag them, install one, and make an older one the latest again
- **Publish/import - OCI registries**: publish a version's `pixi.toml` and `pixi.lock` to OCI registries, and import them as a project on another machine
- **Push/pull - Nebi server**: push a project's versions to a Nebi server, and pull or import them on a different machine

## Desktop application

The [desktop app](/ui/) is another tool for managing Pixi workspaces on your local machines. It supports all the CLI workflows through a graphical / app interface.

## OCI Registries

Nebi can publish **project bundles** to any [OCI-compliant registry](/registry-setup/) such as GitHub Container Registry, Quay.io, or self-hosted registries. A bundle holds a version's `pixi.toml` and `pixi.lock`.

- Publishing is done from a client: the CLI (`nebi publish`) or the desktop app. The server publishes nothing and holds no registry credentials
- The desktop app includes a registry browser for discovering and importing published bundles

Bundles are packed into an OCI Image Manifest with custom media types for `pixi.toml` and `pixi.lock`. A version is published under `<namespace>/<project name>:<short version ID>` unless `--repo` and `--tag` say otherwise.

## Nebi Server

`nebi-server` is the team deployment of Nebi: the server clients push project versions to and pull them from. It is being reworked, and currently serves its HTTP API only, with no web UI.

- **Authentication**: standard OIDC. Users sign in with your identity provider (for example Keycloak) and Nebi only validates the access tokens it issues; authentication can also be turned off entirely for trusted networks
- **Roles**: each project has owners, and users and groups can be given Owner, Can edit or Can view on it; admins, from identity-provider groups, can do everything on every project
- **API**: a REST API under `/api/v1`, described by the OpenAPI spec at `/api/v1/openapi.yaml`
- **Central database**: SQLite (default) or PostgreSQL. The server stores files and compares IDs: it solves, installs and runs nothing, runs no background jobs and never sees a registry credential

Learn more: [Nebi server setup](/server-setup/).

## Local web app

`nebi-web` serves the bundled React frontend for a single-user local workflow. It listens on `127.0.0.1` only and prints a one-time sign-in URL; every API request needs the session token that URL carries. Only one `nebi-web` or desktop app runs for a data directory at a time: a second one prints the running app's URL and exits.
