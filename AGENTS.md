# AGENTS.md

This file provides guidance to AI coding agents when working with code in this repository.

## What Nebi is

Nebi is environment management for teams, built on top of [Pixi](https://pixi.sh). It versions, shares, and access-controls Pixi/uv environments, syncing them between machines and OCI registries (Quay, GHCR, etc.). It ships separate CLI, server, local web, and Wails desktop executables from one codebase.

## Commands

Run from the repo root unless noted.

```bash
# Dev (hot reload, frontend + backend together)
make dev             # frontend :8461, backend :8460, docs :8460/docs (config.yaml: auth.type none)

make install-tools   # installs swag, air, golangci-lint v2.12.2

# Build
make build           # CLI + server + local web binaries
make build-frontend  # both React apps, copies dist into internal/frontend/dist
make build-backend   # regenerates swagger, then go build (needs internal/frontend/dist/{client,server} to exist)
make build-desktop   # Wails desktop app → build/bin/Nebi.app (executable: nebi-desktop)

# Lint / format (match CI)
make lint                          # go fmt + golangci-lint
cd frontend && npm run ci          # biome ci (frontend lint, what CI runs)
cd frontend && npm run check:fix   # biome autofix

# Tests
make test                                    # go test -tags=e2e -v ./...
go test -tags=e2e ./internal/service/...     # one package
go test -tags=e2e -run TestName ./cmd/nebi-cli   # one test
make test-pixi                               # pixi integration tests
cd frontend && npm test                      # vitest run (single run)
cd frontend && npm run test:watch

make swagger         # regenerate API docs from annotations, and the code generated from internal/server/api/openapi.yaml
```

> **Build ordering matters.** The backend embeds `internal/frontend/dist/client` and `internal/frontend/dist/server` via `go:embed`, so the frontend must be built (or stubbed with an `index.html` in each embedded app directory) before the Go binary will compile. `make build` handles this; CI builds the frontend as a separate job and downloads the artifact before the backend job.

> **Go tests require `-tags=e2e`.** End-to-end tests live behind that build tag and CI always passes it. A plain `go test ./...` skips them.

## Architecture

### Separate Binaries
- `cmd/nebi-cli/main.go` — the **CLI client** binary. Uses cobra; subcommands (`init`, `push`, `pull`, `diff`, `login`, …) are one file each in `cmd/nebi-cli/`.
- `cmd/nebi-server/main.go` — the **team server** binary. It boots the HTTP API server and worker in team mode.
- `cmd/nebi-web/main.go` — the **local web** binary. It calls the `internal/client/web` composition root: the process takes the job-runner owner lock for its data directory, opens `nebi-client.db`, and serves the client API (contract in `internal/client/api`, server in `internal/client/server`, behind a session token) and the client UI (`internal/client/ui`) on `127.0.0.1` only. It prints a one-time sign-in URL.
- `main.go` (repo root, `package main`) — the **Wails desktop app**. It calls the `internal/client/desktop` composition root, which runs the same startup and serves the client API and UI to its window in-process (no Wails bindings) and on a loopback port the OS picks, for the CLI.
- `internal/client/boot` holds the startup and shutdown both roots share, including what a second instance does when another process owns the database. The old local-mode server (`internal/server` + `internal/api`) is still used by the team server and the CLI end-to-end tests, but no longer by these two binaries.

### Local mode vs. team mode
This is the single most important architectural distinction. `config.IsLocalMode()` reflects the explicit runtime mode selected by the binary entry point:
- **local** (desktop / single user): authentication is bypassed, casbin RBAC checks are skipped, all workspaces are visible, no encryption key needed.
- **team** (multi-user server): OIDC resource server (clients send access tokens issued by the identity provider; nebi never mints tokens), casbin RBAC enforcement, owner + permission/group-based workspace filtering, encrypted credentials. `auth.type: none` turns authentication off in team mode: every request runs as the implicit `local-user`, who is made an admin.

When changing auth, visibility, or permissions, check both branches — see `internal/api/router.go` and the `isLocal` flags threaded through `internal/service`.

### Backend layers (`internal/`)
- `api/` — Gin router (`router.go`), `handlers/` (HTTP), `middleware/` (auth, RBAC, CORS, logging). The router wires together all dependencies based on mode.
- `service/` — business logic, the layer handlers call. Workspace lifecycle, publishing, permissions, groups, jobs.
- `db/` + `models/` — GORM models and migrations (SQLite by default; DSN via `NEBI_DATABASE_DSN`). `db.Migrate` runs server tables; `store.MigrateServerDB` adds local-mode store tables.
- `store/` — the **CLI-side** local index, config, and credentials (keyring). Distinct from the server's `db`; this is what the CLI reads/writes on the user's machine.
- `cliclient/` — HTTP client the CLI commands use to talk to a remote server (mirrors the handler endpoints).
- `auth/`, `rbac/`: authenticators (local for local mode and `auth.type: none`, OIDC resource server for team mode) and casbin enforcer/provider. nebi has no user management: users are provisioned from token claims through `auth.findOrCreateFederatedUser`, which matches existing identities only by `(issuer, subject)` and never by mutable username/email claims (a colliding new identity gets a suffixed username instead). Groups and the admin role are reconciled from the token's `groups` claim (`auth.oidc_admin_groups`); there are no nebi-managed groups. `auth/authtest` is an in-process OIDC provider for tests.
- `oidcclient/`: client side of the login: device authorization grant (with PKCE) and a refreshing token source, shared by the CLI and the desktop app's remote connection.
- `queue/` (in-memory) + `worker/` + `executor/` (local or docker) — async job pipeline. Long operations (env builds, installs) are enqueued, run by the worker through an executor, with output streamed via `logstream/`.
- `pixi/` — pixi integration (`PixiManager`). This is where pixi commands are shelled out.
- `oci/` — push/pull of environments to OCI registries.
- `swagger/` — generated; do not hand-edit (run `make swagger`).

### Frontend (`frontend/`, npm workspaces embedded into the binary)
- `apps/client/` — local browser and desktop app, built to `dist/client`.
- `apps/server/` — team server app, built to `dist/server`.
- `packages/ui/` — shared presentational components and theme; no application API calls or stores.
- `internal/frontend/` — embeds both builds and provides static serving and SPA fallback.

Application `src/` paths below are relative to each app. `npm run dev` runs the client; `npm run dev:server` runs the server. `make dev` defaults to the server frontend (`FRONTEND_APP=client` selects the client frontend and local web backend).
`make dev` prepares empty embed files on a clean checkout; Vite serves the UI.
React 19 + TypeScript + Vite, **shadcn/ui + Tailwind v4**, tooled with **Biome** (not ESLint/Prettier) and **Vitest** (jsdom + MSW). Note state management here is **Zustand** (`src/store/`, e.g. `authStore`, `modeStore`) plus **TanStack Query** for server data — `src/api/*.ts` are the typed API clients (axios), one per backend resource. Pages in `src/pages/`, feature components grouped under `src/components/`. The Go entry point selects the client/server bundle; both apps retain `modeStore`, which loads runtime mode, features, and logout configuration from `/version`, and `viewModeStore` for local or remote data. Mode-dependent branches remain intact in this structural split.

In dev the Vite server (`:8461`) proxies to the backend (`:8460`); in production the built `dist` is served by the Go binary itself.

Two frontend invariants worth knowing (see issue #217):
- **TanStack Query `networkMode` follows runtime mode.** Initial defaults in each app’s `src/lib/queryClient.ts` are `'always'` for the client and `'online'` for the server; the retained `modeStore` also applies the mode resolved from `/version`. Local (desktop) mode uses `'always'` because the loopback backend stays reachable even when the OS reports offline; team mode uses `'online'` because the API is a real network hop. Every query and mutation inherits this default — don't pin `'online'` in a code path that can run in the desktop app, or offline events will wedge loopback queries in `paused`.
- **`GET /remote/server` reporting `status: 'connected'` means a server URL + token are stored** (a local DB read), not that the remote is reachable. Reachability surfaces as errors on the remote data queries; pages gate remote data and the unreachable banner with `useRemoteView()` from `src/hooks/useRemote.ts`, and consume the `isFirstLoad` / `isUnreachable` flags the remote query hooks return rather than re-deriving them from TanStack internals. Any query whose `isUnreachable` flag a page renders must keep retrying on its own — `pollWithErrorBackoff` if it polls anyway, `retryWhileUnreachable` if it shouldn't poll while healthy — because an errored query without an interval only refetches on remount (`refetchOnWindowFocus` is `false` app-wide, so focus is not a recovery path), so the banner would stick after the server recovered. Queries wrapped in `withRemoteFlags` must also pin `notifyOnChangeProps` (the wrapper spreads the result, which otherwise marks every field tracked and re-renders consumers on every poll tick). The remote workspace *detail* page (`RemoteWorkspaceDetail.tsx`) and the per-workspace hooks predate this pattern and are not yet migrated (tracked in https://github.com/nebari-dev/nebi/issues/507). If that status ever becomes a real liveness probe, revisit the banner logic, which assumes it never flips on remote outages.

## Conventions
- Backend lint is `golangci-lint` (config in `.golangci.yml`); frontend lint/format is Biome (`frontend/biome.json`). CI runs `biome ci` and `go test -tags=e2e -race`.
- After changing API handler annotations, run `make swagger` so `internal/swagger` (team server) and `internal/client/api/openapi` (client API) stay in sync.
- The reworked team server's API is spec-first: `internal/server/api/openapi.yaml` is written by hand, and `make swagger` generates the server's strict handler interface into `internal/server/api/apigen` and the client into `internal/client/sdk/server/serverapi` with the pinned `oapi-codegen` (`OAPI_CODEGEN_VERSION` in `.github/tool-versions.env`). Edit the spec, never the generated files, and commit both. `internal/server/api/apitest` is a stand-in server for client tests.
- The CLI, `nebi-web` and the desktop app share one data dir, so they share the database and the owner lock: `NEBI_DATA_DIR` when set, else the OS app-data dir (`~/Library/Application Support/nebi` on macOS, `%APPDATA%\nebi` on Windows, `~/.local/share/nebi` elsewhere). See `internal/datadir`, which `store.DefaultDataDir` and `boot.DataDir` both use (`internal/client` must not import `internal/store`).
- **Breaking changes are fine.** The UX rework on `ux-rework-dev` does not have to stay backwards compatible with `main`. Don't add compatibility shims, migrations of old data, deprecated aliases or fallbacks for old behaviour, in the CLI, the APIs, the database schema or the on-disk and registry formats. Change or remove the old behaviour outright.
