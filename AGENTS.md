# AGENTS.md

This file provides guidance to AI coding agents when working with code in this repository.

## What Nebi is

Nebi is environment management for teams, built on top of [Pixi](https://pixi.sh). It versions, shares, and access-controls Pixi/uv environments, syncing them between machines, a team server and OCI registries (Quay, GHCR, etc.). It ships separate CLI, server, local web, and Wails desktop executables from one codebase.

## Commands

Run from the repo root unless noted.

```bash
# Dev (hot reload)
make dev             # client UI from Vite :8461 + nebi-web on 127.0.0.1:8460
make dev-server      # server UI from Vite :8461 + nebi-server API on :8460/api/v1 (config.yaml: auth.type dummy)

make install-tools   # installs swag, oapi-codegen, air, golangci-lint v2.12.2

# Build
make build           # CLI + server + local web binaries
make build-frontend  # both React apps, copied into internal/frontend/{clientapp,serverapp}/dist
make build-backend   # regenerates the API code, builds the frontend, then nebi-server and nebi-web
make build-desktop   # Wails desktop app → build/bin/Nebi.app (executable: nebi-desktop)

# Lint / format (match CI)
make lint                          # go fmt + golangci-lint
cd frontend && npm run ci          # biome ci (frontend lint, what CI runs)
cd frontend && npm run check:fix   # biome autofix

# Tests
make test                                    # go test -tags=e2e -v ./...
go test -tags=e2e ./internal/server/...      # one package (set NEBI_TEST_POSTGRES_DSN to also run on Postgres)
go test -tags=e2e -run TestName ./internal/client/cli   # one test
make test-pixi                               # the tests that run real pixi (NEBI_TEST_PIXI, else the pixi on PATH)
cd frontend && npm test                      # vitest run (single run)
cd frontend && npm run test:watch
cd frontend && npm run test:e2e:client       # builds nebi-web, a pixi stand-in and a team server, then Playwright against them (NEBI_E2E_CLIENT_PORT)
cd frontend && npm run test:e2e:server       # builds the server app and nebi-server, then Playwright against it with auth.type dummy (NEBI_E2E_SERVER_PORT)

make swagger         # client API spec from annotations, Go code from internal/server/api/openapi.yaml, and both apps' schema.gen.ts (needs Node and `npm ci` in frontend)
make docs-cli        # writes docs/src/content/docs/cli-reference.md from the nebi commands' help texts
```

> **Build ordering matters.** `internal/frontend/clientapp` embeds `clientapp/dist` and `internal/frontend/serverapp` embeds `serverapp/dist` via `go:embed`, so the frontend must be built (or stubbed with an `index.html` in each, `make prepare-frontend-embed`) before `nebi-web`, `nebi-server` (which embeds and serves the server UI), the desktop app or `./...` compile. Each binary embeds only its own app. `make build` handles this; CI builds the frontend as a separate job and downloads the artifact before the backend job.

> **Go tests require `-tags=e2e`.** End-to-end tests live behind that build tag and CI always passes it. A plain `go test ./...` skips them.

## Architecture

### Separate Binaries
- `cmd/nebi-cli/main.go`: the **CLI client** binary `nebi`. It only runs `internal/client/cli.Execute` and exits with the code of its `*ExitError`; a test keeps it from importing anything else of nebi. The commands are cobra, one file per command in `internal/client/cli`, and run the SDK in-process when they get the owner lock, or go through the running app's client API. `cmd/nebi-cli/gendocs` writes the CLI reference page.
- `cmd/nebi-server/main.go`: the **team server** binary. It passes `--host`, `--port` and the build to `internal/server.Run` and stops it on SIGINT or SIGTERM.
- `cmd/nebi-web/main.go`: the **local web** binary. It calls the `internal/client/web` composition root: the process takes the job-runner owner lock for its data directory, opens `nebi-client.db`, and serves the client API (contract in `internal/client/api`, server in `internal/client/server`, behind a session token) and the client UI (`internal/client/ui`) on `127.0.0.1` only. It prints a one-time sign-in URL. To be embedded behind a host's reverse proxy (https://github.com/nebari-dev/nebi/issues/746), `--base-path` serves everything under a path and `--allowed-origin` lets pages of an origin frame the UI and call the API; the proxy adds the token from `owner.json` as a bearer header (`Guard` in `internal/client/server/session.go`).
- `main.go` (repo root, `package main`): the **Wails desktop app**. It calls the `internal/client/desktop` composition root, which runs the same startup and serves the client API and UI to its window in-process (no Wails bindings) and on a loopback port the OS picks, for the CLI. It is never framed.
- `internal/client/boot` holds the startup and shutdown both roots share, including what a second instance does when another process owns the database.

### Client and server
The client (`nebi-web`, the desktop app and the CLI, under `internal/client`) and the team server (`nebi-server`, under `internal/server`) are two separate programs with two separate databases. No non-test package under `internal/server` imports `internal/client` (`internal/server/core/imports_test.go` checks it); tests may use the generated server client, `internal/client/sdk/server/serverapi`, to exercise the API. What both need lives in `internal/artifact`. There is no local mode in the server: it has one mode. The design is https://github.com/nebari-dev/nebi/issues/737.

### Team server (`internal/server`)
- `server/`: the composition root. `Run` reads the server's own configuration (`server.*`, `database.*`, `auth.*`, `log.*` and `limits.request_body_bytes` from `config.yaml` and `NEBI_` variables; any other key is ignored), opens the database, runs `core.Migrate`, builds `core`, `api` and `ui` and serves, then stops taking requests on a signal and lets the running ones finish within 30 seconds. It starts nothing else: no queue, worker, executor or job.
- `server/core/`: the data and every rule: GORM models and migration (SQLite or Postgres; a database that an older server used is refused, nothing is migrated), who a caller is, the roles Owner, Can edit and Can view given to users or groups (any Owner share, of a user or a group, satisfies the last-owner rule), sharing and user and group search, and the audit log, written in the transaction of each change. Every function that touches a project takes the caller and checks the role itself; an admin passes every check. It imports no `net/http` and reads no configuration.
- `server/api/`: maps `core` to HTTP: the router, the middleware (recover, body limit, request log, headers, authentication), token verification and the error format `{"error": {"code", "message", "details"}}`. `ServerAPIVersion` is 1.1. The server is an OIDC resource server: clients send access tokens issued by the identity provider and nebi never mints tokens. Users are matched only by `(issuer, subject)`, and groups and admin status come from the token's `groups` claim (`auth.oidc_admin_groups`). `auth.type: dummy` is for development and tests only: it believes any JWT with a `user` claim, checking no signature, issuer, audience or expiry, and reads its `groups` claim the same way; it logs a warning at start.
- `server/ui/`: serves the server UI from `internal/frontend/serverapp` with its own headers (CSP with nonces, `frame-ancestors 'none'`). Routes under `<server.base_path>/api/v1` are the API (an unknown one is a JSON 404, as is any path outside the base path); every other path under the base path gets the server UI.
- `server/core/coretest` runs a test on SQLite and on Postgres (`NEBI_TEST_POSTGRES_DSN`, and `NEBI_TEST_POSTGRES_REQUIRED` to make a missing Postgres a failure, as CI does). `server/servertest` starts the real server in-process for tests, with `internal/auth/authtest` as the identity provider or a dummy server.

### Other backend packages (`internal/`)
- `client/`: `api` (contract), `apiconv` (SDK results to API types), `server` (HTTP server and session guard), `cli`, `sdk/{local,registry,server,exec}` (projects and versions, OCI registries, the team server connection with its generated `serverapi` client, running pixi), `jobs` (job runner and owner lock), `secrets`, `setup`, `wire` (the SDK migrations and the local SDK's hooks, which `boot` and `cli` share), `boot`, `web`, `desktop`, `ui`.
- `artifact/`: what the client and the server compute from a version's files (version IDs, comparisons, limits).
- `frontend/`: a `net/http` static handler for a built app (SPA fallback, base path and CSP nonces injected into `index.html`), and `clientapp`/`serverapp`, the two embeds.
- `oidcclient/`: client side of the login: discovery, the device authorization grant (with PKCE) and refresh, called by `internal/client/sdk/server`.
- `auth/authtest`: an in-process OIDC provider for tests.
- `pixi/`: the minimum pixi version and its check (`CheckVersion`), called by `internal/client/sdk/exec`, which is where pixi commands are run.
- `datadir/`, `contenthash/`, `limits/`, `process/`: the data directory, the content hash of a `pixi.toml` and `pixi.lock`, the size caps of a bundle's files, and process groups for the commands `sdk/exec` runs.

### Frontend (`frontend/`, npm workspaces embedded into the binaries)
- `apps/client/`: the client UI of `nebi-web` and the desktop app, built to `internal/frontend/clientapp/dist`.
- `apps/server/`: the server UI of `nebi-server` (https://github.com/nebari-dev/nebi/issues/742): sign-in and one page, `/projects`, with the share dialog and delete, built to `internal/frontend/serverapp/dist`.
- `packages/ui/` (`@nebi/ui`): presentational components (shadcn/ui on Base UI from the `@nebari` registry, the share dialog, state badges, banners, the log viewer, the package diff table, form fields, version name), theme, fonts and styles; no API calls or app stores.

React 19 + TypeScript + Vite, **Tailwind v4**, tooled with **Biome** (not ESLint/Prettier), **Vitest** (jsdom + MSW) and **Playwright**. In dev the Vite server (`:8461`) proxies `/api` to the backend (`:8460`), adding `nebi-web`'s session token from `owner.json`; in production the Go binary serves the built app. Both binaries inject their base path as `window.__NEBI_BASE_PATH__`; the router, the API modules and downloads read it (`src/lib/basePath.ts`).

The client app (paths relative to `apps/client`):
- **Only the client API.** `src/api/*.ts` has one module per resource over the generated `schema.gen.ts` (`npm run generate:client-types`, from `internal/client/api/openapi`); no component calls `fetch` itself. Every refusal is one `ApiError` (`status`, `code`, `message`, `details`). The page never holds a token: `nebi-web` sets an HttpOnly cookie from its sign-in URL, and a 401 shows the session-over page and retries nothing.
- **Server data is in TanStack Query only,** with `networkMode: 'always'` for queries and mutations (`src/lib/queryClient.ts`): the API is on loopback or in-process, so the OS reporting offline must not pause it. `refetchOnWindowFocus` is off; screens learn of changes by polling at the intervals in `src/lib/polling.ts` (only while visible, faster while a job runs). The API reports server reachability itself (`GET /server`, `sync_state`); screens render those fields and derive nothing from query errors.
- **Loading:** a page keeps its frame and shows real headings with skeletons where data goes (`TableSkeleton`, `DetailSkeleton` and `LoadingRegion` in `@nebi/ui/components/loading-skeletons`; `QueryState` takes one as `loading`), or `LoadingState` for a small area. Both carry `delayed-appear`, which hides them for 200 ms, so a fast load shows nothing. Read what a page needs in parallel, in its `Component`, not in a child that mounts after the first answer. Links to a project or a version prefetch on hover and focus (`src/hooks/usePrefetchProject.ts`). `src/routes.tsx` loads the first page's code before the first render and the rest when the browser is idle.
- **Page identity:** `pageOf` (`src/lib/page.ts`) says which paths are one page. A project and its versions are, so choosing a version keeps the rail, its scroll position and the focus. `AppFrame` remounts, eases in and scrolls only for another page; Back restores the scroll position.
- **Motion:** every animation is gated on `motion-safe:` and uses the theme's tokens (`--duration-*`, `--ease-*`). A dialog that a row opens keeps its target until its exit animation ends (`useDialogTarget`), so do not unmount it on close.
- **Jobs:** a call that starts one goes through `useStartJob` (`src/hooks`), the window watches it (`src/store/watchedJobs.ts`), `JobToasts` shows it, and when it ends the keys `JOB_INVALIDATIONS` in `src/lib/jobs.ts` lists for its type are invalidated. No screen polls a list to see whether its own job ended.
- **Errors:** `src/lib/errors.ts` maps every error code to text; `errors.test.ts` reads the `Code*` constants from the Go source and fails on a missing one.
- **Zustand** (`src/store`) holds UI state that is not from the API only (watched jobs, list search and sort, the session state). One page store keeps a copy of API data: `src/pages/projects-list/store.ts` keeps the version a row had installed when an install started from it, with the install's job, because `GET /projects` clears `installed_version` while the project installs and the row keeps showing that version until the install ends. Preferences (tour seen, theme) are in local storage (`src/lib/preferences.ts`).
- **Pages** are one directory each under `src/pages/<screen>/`, loaded lazily from `src/routes.tsx`; a control another feature owns goes in the page's `slots/` and takes IDs only. Features shared by pages are in `src/features/` (sync, publish, registry-import, server-import, access, tour, embedding). `src/lib/hostBridge.ts` with `features/embedding` posts `nebi:job-completed` to an allowed parent origin when framed (never `*`), and listens for nothing.
- **Tests:** component tests render through `renderApp` (`src/test/render.tsx`) with MSW, where an unhandled request is an error. `frontend/e2e-client` runs against a real `nebi-web` with a pixi stand-in (`internal/client/sdk/exec/fakepixi`) and an in-process team server (`e2e-client/teamserver`); `frontend/e2e-server` against a real `nebi-server`; `frontend/e2e` is the server UI on Vite with the API mocked.

The server app is built on the server API alone: types generated from `internal/server/api/openapi.yaml` (`npm run generate:server-types`), TanStack Query with `networkMode: 'online'`, and sign-in in the page (authorization code with PKCE, or a username and groups on a `dummy` server) with the tokens kept in memory only.

## Conventions
- Backend lint is `golangci-lint` (config in `.golangci.yml`); frontend lint/format is Biome (`frontend/biome.json`). CI runs `biome ci` and `go test -tags=e2e -race`.
- After changing the client API's handler annotations, run `make swagger` so `internal/client/api/openapi` and `apps/client/src/api/schema.gen.ts` stay in sync. `ClientAPIVersion` (`internal/client/api/api.go`, also the `@version` annotation) is written to `owner.json` and checked by the CLI: an added endpoint or field raises the minor version, a breaking change raises the major and resets the minor. The team server has no annotations and no Swagger UI.
- The reworked team server's API is spec-first: `internal/server/api/openapi.yaml` is written by hand, and `make swagger` generates the server's strict handler interface into `internal/server/api/apigen`, the client into `internal/client/sdk/server/serverapi` with the pinned `oapi-codegen` (`OAPI_CODEGEN_VERSION` in `.github/tool-versions.env`), and `apps/server/src/api/schema.gen.ts`. Edit the spec, never the generated files, and commit them all. `internal/server/api/apitest` is a stand-in server for client tests.
- After changing a command, a flag or a help text in `internal/client/cli`, run `make docs-cli` and commit `docs/src/content/docs/cli-reference.md`; never edit that page by hand. CI and `go test ./cmd/nebi-cli/gendocs` fail when it is stale.
- The CLI, `nebi-web` and the desktop app share one data dir, so they share the database and the owner lock: `NEBI_DATA_DIR` when set, else the OS app-data dir (`~/Library/Application Support/nebi` on macOS, `%APPDATA%\nebi` on Windows, `~/.local/share/nebi` elsewhere). See `internal/datadir`, which `setup.DataDir` uses (and `boot.DataDir` through it).
- **Breaking changes are fine.** The UX rework on `ux-rework-dev` does not have to stay backwards compatible with `main`. Don't add compatibility shims, migrations of old data, deprecated aliases or fallbacks for old behaviour, in the CLI, the APIs, the database schema or the on-disk and registry formats. Change or remove the old behaviour outright.
