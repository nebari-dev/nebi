# Nebi Frontend

The two web apps of Nebi and the components they share, as npm workspaces:

- `apps/client`: the client UI, served by `nebi-web` (in the browser, on
  `127.0.0.1`) and by the desktop app (in its window). It calls the client
  API, `/api/v1` of the process that serves it.
- `apps/server`: the team server's UI, served by `nebi-server`. It calls the
  team server's API.
- `packages/ui` (`@nebi/ui`): presentational components, theme and styles,
  shared by both apps.

## Tech stack

React 19 and TypeScript, Vite, Tailwind CSS v4 with the Nebari design system
(shadcn/ui on Base UI, `packages/ui/src/components/ui`), TanStack Query for
server data, Zustand for the little UI state there is, React Router v7,
lucide-react icons, openapi-typescript for the API types, Vitest with MSW for
unit tests, Playwright with axe for end-to-end and accessibility tests, and
Biome for lint and format.

## Layout

```text
frontend/
├── apps/
│   ├── client/               # The client UI → dist/client
│   │   └── src/
│   │       ├── api/          # One module per resource of the client API, http.ts, errors.ts,
│   │       │                 # types.ts and schema.gen.ts (generated: never edit)
│   │       ├── hooks/        # One file per resource: query keys and shared reads;
│   │       │                 # useStartJob, useJobLog, useServerActions, useUnsavedChangesGuard
│   │       ├── lib/          # errors (the error map), polling, jobs, preferences, basePath, queryClient
│   │       ├── store/        # watchedJobs, listState, session (Zustand)
│   │       ├── components/   # The frame (layout/), job toasts, QueryState, dialogs
│   │       ├── features/     # Feature pieces several pages share, one directory each
│   │       ├── pages/        # One directory per page, loaded when first visited
│   │       ├── routes.tsx    # The routes
│   │       └── test/         # Test setup, MSW, rendering helpers
│   └── server/               # The team server's UI → dist/server
├── packages/ui/              # @nebi/ui: presentational only
├── public/                   # Icons shared by both builds
├── e2e/                      # The server UI on Vite with the API mocked, and shared helpers
├── e2e-client/               # The client UI against a real nebi-web and team server
├── e2e-server/               # The server UI against a real nebi-server
└── scripts/                  # copy-dist.mjs, generate-client-types.mjs
```

`@nebi/ui` takes props and emits events: it never imports an app, calls an
API or reads an app's store.

### The client app

- **API.** The types come from the client API's spec,
  `internal/client/api/openapi/clientapi_swagger.json`, generated into
  `apps/client/src/api/schema.gen.ts` by `npm run generate:client-types`
  (`make swagger` runs it, and CI fails when the file is stale). Each
  resource has one module in `src/api/` with a typed function for every
  operation, built on `request()` in `api/http.ts`, which sends same-origin
  requests under the base path and throws one `ApiError` (`status`, `code`,
  `message`, `details`). The page never handles a token: `nebi-web`'s
  session is an HttpOnly cookie, set by the one-time sign-in URL it prints,
  and the desktop window needs none. A 401 means `nebi-web` restarted: the
  app shows the session-over page and retries nothing.
- **Data.** TanStack Query holds every server read, with `networkMode:
  'always'` (the API is on this machine). The hooks in `src/hooks/` build
  their keys with one factory per resource and poll with the intervals of
  `src/lib/polling.ts`, only while the page is visible and faster while a
  job runs. A call that starts a job goes through `useStartJob`: the window
  watches the job, shows it as a toast with Cancel, reports how it ended,
  and invalidates the keys `src/lib/jobs.ts` lists for its type.
- **Errors.** `src/lib/errors.ts` has the words for every error code of the
  API; a test reads the codes from the Go source and fails on a missing one.
- **Routes.** `/projects`, `/projects/new`, `/projects/:id`,
  `/projects/:id/versions/new`, `/projects/:id/versions/:version`,
  `/projects/:id/compare`, `/jobs`, `/jobs/:id`, `/registries`, `/server`;
  `/` goes to `/projects`, and anything else is not found.

### The server app

The server UI of https://github.com/nebari-dev/nebi/issues/742: sign-in
(`/login`, `/auth/callback`) and one page, `/projects`, the server's
projects with search and sort in the browser, the share dialog and delete.
The page signs in at the identity provider itself (authorization code with
PKCE, `src/auth/oidc.ts`) and keeps the tokens in memory only; on a server
with `auth.type: dummy` it asks for a username and groups and makes the
unsigned token itself (`src/auth/dummy.ts`). Its API types are generated
from `internal/server/api/openapi.yaml` into
`apps/server/src/api/schema.gen.ts` (`npm run generate:server-types`, which
`make swagger` runs). It uses `networkMode: 'online'`: the API is across the
network.

### Embedding

`make build-frontend` and the Wails build use `npm run build:embed` to build
both apps and copy each into the embed of its binary:
`internal/frontend/clientapp/dist` (`nebi-web`, the desktop app) and
`internal/frontend/serverapp/dist` (`nebi-server`). The binary injects its
base path as `window.__NEBI_BASE_PATH__`; the apps read their router's
basename, their API URL and the URLs of the assets their code imports from
it.

## Getting started

Node.js 22 (22.22.2 or newer), 24 (24.15 or newer) or 26+, and npm. The locked test dependencies set this floor: jsdom needs `^22.22.2 || ^24.15.0 || >=26.0.0`, so Node 23 and 25 are not supported.

```bash
cd frontend
npm ci
```

### Development

From the repository root, `make dev` runs the client UI on Vite
(http://localhost:8461) and `nebi-web` on `127.0.0.1:8460` with hot reload.
The Vite proxy sends `/api` to `nebi-web` with the session token from
`owner.json` in its data directory (`NEBI_DATA_DIR`, or the OS app-data
directory), so the page itself has no token; requests from other web pages
get none. `make dev-server` does the same for the server UI and
`nebi-server`.

From `frontend/`, `npm run dev` and `npm run dev:server` start one Vite
server each.

### Build

```bash
npm run build         # both apps, and a typecheck of @nebi/ui
npm run build:embed   # the same, then copies them into Go's embeds
```

### Tests

```bash
npm test                  # Vitest: client, server and @nebi/ui, once
npm run test:watch        # the same, watching
npm run ci                # Biome, as CI runs it

npx playwright install    # once
npm run test:e2e          # the server UI on Vite with the API mocked, three browsers
npm run test:e2e:server   # the server UI against a real nebi-server (needs Go)
npm run test:e2e:client   # the client UI against a real nebi-web and team server (needs Go)
npm run test:a11y         # the @a11y tests of e2e/ and e2e-client/
```

`npm run test:e2e:client` runs `e2e-client/build.mjs`, which builds the
client app into `nebi-web`'s embed and `.e2e/nebi-web`, a stand-in for pixi
(`.e2e/fakepixi`, from `internal/client/sdk/exec/fakepixi`) and a team server
(`.e2e/teamserver`, from `e2e-client/teamserver`, which starts
`internal/server/servertest` with dummy sign-in). The global setup starts the
team server and `nebi-web` on an empty data directory and reads the one-time
sign-in URL `nebi-web` prints. Tests import `test` and `expect` from
`e2e-client/fixtures.ts`, whose `nebi` fixture signs a page in, creates a
project and waits for its job through the API, connects to the team server
as a dummy user, and restarts `nebi-web`.

## Adding a component of the design system

Components of the Nebari registry go to `packages/ui/src/components/ui`
(see the `nebari-ui` skill in `.claude/skills`); Biome does not lint that
directory, as the files are the registry's.
