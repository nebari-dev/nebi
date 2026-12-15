# Nebi Frontend

Modern React frontend for the Nebi environment management system.

## Tech Stack

- **React 19** with TypeScript
- **Vite** - Fast build tool and dev server
- **Tailwind CSS v4** - Utility-first CSS framework
- **shadcn/ui** - Beautiful, accessible component library
- **TanStack Query (React Query)** - Powerful server state management
- **Zustand** - Lightweight client state (client app: auth session, app mode)
- **React Router v7** - Client-side routing
- **Axios** - HTTP client (client app)
- **oidc-client-ts** and **openapi-typescript** - The server app's sign-in and
  API types
- **Lucide React** - Icon library

## Features

- ✅ Sign-in through the identity provider (OIDC, PKCE); local client login bypass
- ✅ Environment management (create, view, delete)
- ✅ Package installation and removal
- ✅ Real-time job status updates (2-second polling)
- ✅ Job log viewing
- ✅ Responsive design with Tailwind CSS
- ✅ Clean, minimal UI with shadcn components

## Project Structure

```text
frontend/
├── apps/
│   ├── client/           # Local browser / desktop app → dist/client
│   └── server/           # Team server app → dist/server
├── packages/
│   └── ui/               # Presentational components, theme, and styles
├── public/               # Assets shared by both builds
├── e2e/                  # Browser and accessibility tests (Vite, API mocked)
├── e2e-server/           # Server app against a real nebi-server
├── package.json          # npm workspaces and root commands
└── package-lock.json     # One dependency lockfile
```

Each app owns its routing, API clients, data hooks, stores, and domain types
under `src/`. `@nebi/ui` takes props and emits events; it
must not import either app, fetch application data, or depend on app stores.

The client app retains the original `modeStore`, mode-dependent branches, and
local/remote workflows. `/version` loads runtime mode, features, and the
gateway logout URL before routing, including the existing desktop fallback
when the request fails. It uses `networkMode: 'always'` for its loopback API.

The server app was rebuilt for the reworked server
(https://github.com/nebari-dev/nebi/issues/742): a shell with sign-in, the
frame and the routes. Its API types are generated from
`internal/server/api/openapi.yaml` into `apps/server/src/api/schema.gen.ts`
(`npm run generate:server-types`, which `make swagger` runs; never edit the
file). Each resource has one module in `apps/server/src/api/` built on
`request()` in `api/http.ts`, which sends the access token and throws one
`ApiError` (`status`, `code`, `message`, `details`); no component calls
`fetch`. It uses `networkMode: 'online'`.

`make build-frontend` and the Wails build hook use `npm run build:embed` to
build both apps and copy each into the embed of its binary:
`internal/frontend/clientapp/dist` (`nebi-web`, the desktop app) and
`internal/frontend/serverapp/dist` (`nebi-server`). `internal/frontend`
holds the static file handler both use, with the SPA fallback and the base
path; each binary adds its own CSP with nonces.

## Getting Started

### Prerequisites

- Node.js 20 (20.19 or newer), or Node.js 22.12 or newer (as required by Vite)
- npm (the repository uses npm workspaces and a shared lockfile)
- A matching Nebi backend: `nebi-web` for the client or `nebi-server` for the
  server frontend, normally running on `http://localhost:8460`

### Installation

```bash
# From the repository root
cd frontend
npm ci
```

### Development

From `frontend/`, start the UI for the backend you are running:

```bash
# Client UI for the local web / desktop backend (default)
npm run dev

# Server UI for the team backend
npm run dev:server
```

Both commands use http://localhost:8461 and should be run separately.
From the repository root, `make dev` starts the client UI and the local web
backend (`nebi-web`). It prepares empty embed files when needed; Vite serves the
UI while Go hot reloads. `make dev-server` does the same for the server UI and
`nebi-server`, from the checked-in `config.yaml` (`auth.type: dummy`).

On the UX rework branch, `nebi-web` serves the new client API (#680), which
needs the session token and refuses requests for any host but its own
`127.0.0.1` address. The client dev server proxies `/api` to
`127.0.0.1:8460` and adds the token from `owner.json` in nebi-web's data
directory (`NEBI_DATA_DIR`, or the OS app-data directory), so run both with
the same `NEBI_DATA_DIR`. Requests from other web pages get no token. The
current client screens still call the old local-mode API, so they do not work
against it until the reworked screens land.

The dev server includes:
- Hot Module Replacement (HMR)
- Proxy to backend API at `/api` → `http://localhost:8460` (client: `http://127.0.0.1:8460`, with the session token)

### Build for Production

```bash
# Build both apps and typecheck the shared UI package
npm run build

# Build both apps and copy their assets into Go
npm run build:embed

# Preview the client production build
npm run preview
```

### Testing

```bash
# Run all client, server, and shared UI unit tests once
npm test

# Watch and rerun unit tests across all three workspaces
npm run test:watch

# Optionally watch only one project (@nebi/client, @nebi/server, or @nebi/ui)
npm run test:watch -- --project @nebi/server

# First-time Playwright browser setup
npx playwright install

# Run Playwright e2e tests, including axe accessibility assertions
npm run test:e2e

# Run only the accessibility-tagged Playwright flow
npm run test:a11y

# Build the server app and nebi-server, then run the server app against it
# (needs Go; Chromium only)
npm run test:e2e:server
```

Playwright starts separate client and server Vite instances automatically and
writes an HTML report to `playwright-report/`. After a run, view it with:

```bash
npx playwright show-report
```

## Environment Variables

Create a `.env` file in the frontend directory:

```env
VITE_API_URL=/api/v1
```

## Usage

### Client and Server Access

Open http://localhost:8461 while the corresponding Vite server is running.

- **Client:** `/login` redirects to `/projects`; local access does not require
  signing in. Use **Settings** to connect to a remote team server, then switch
  between local and remote views.
- **Server:** Every page needs a signed-in user. With `auth.type: oidc`, a
  page sends you to the identity provider, which redirects back to
  `/auth/callback` and then to the page. With `auth.type: dummy`, for
  development and testing only, `/login` asks for a username and groups and
  the page makes the unsigned token the server believes. See
  [Server Setup](../docs/src/content/docs/server-setup.md#authentication) for the
  provider configuration.

### Managing Projects

1. Open **Projects** and choose **New Project**.
2. Enter the project name and configuration in the `pixi.toml` editor.
3. Choose **Create & Save**, then follow progress in the project's **Jobs** tab.

Select a project to inspect its overview, packages, configuration, and jobs.
Use its delete action to remove it after confirming the dialog.

### Managing Packages

The **Packages** tab lists installed packages. Edit dependencies in the
project's **Configuration** tab, then use **Save & Install** to apply them.
Track the operation in the project's **Jobs** tab.

### Viewing Jobs

1. Navigate to the "Jobs" tab
2. Click on a job to expand and view:
   - Job status
   - Logs
   - Error messages (if any)
   - Metadata

Jobs auto-refresh every 2 seconds for real-time updates.

## API Integration

Both apps communicate with their backend through REST APIs:

- **Client:** Uses the local backend, which bypasses authentication. It keeps
  queries and mutations running while the OS reports offline. Remote-view
  requests go through that local backend to the connected team server.
- **Server:** The SPA is a public OIDC client (`oidc-client-ts`, authorization
  code + PKCE). Tokens are kept in memory only, never in web storage or a
  cookie; the refresh token renews the access token while the tab is open,
  and a reload signs in again through the identity provider. Only the state
  of a sign-in in progress (PKCE verifier, state, nonce) is in
  `sessionStorage`, and it is removed when the provider redirects back.
  Queries and mutations pause while the browser reports offline.
- **Updates:** Project, package, and job hooks poll for progress. Client remote
  queries use their own retry and polling policies to recover from outages.

The server app's `request()` sends the access token as a Bearer header; on a
401 it renews the token once and retries, and otherwise sends the user to
sign in, coming back to the page afterwards.

## Styling

The app uses Tailwind CSS v4 with a custom theme:

- Shared theme and component styles are defined in `packages/ui/src/index.css`.
- Each app imports the shared styles from its own `src/index.css` and scans
  only its own source tree; the shared stylesheet scans shared UI components.
- shadcn/ui components for consistency
- Responsive design with mobile support
- Dark mode support (theme variables included)

## Key Features

### Real-time Updates

Jobs, environments, and packages automatically refresh every 2 seconds using React Query's `refetchInterval`.

### Protected Routes

Every route of the server app but `/login` and `/auth/callback` sits under
`RequireCaller`, which sends a page without a signed-in user to sign in. The
client app bypasses the login gate.

### Status Badges

Visual indicators for:
- Environment status: pending, creating, ready, failed, deleting
- Job status: pending, running, completed, failed
- Job type: create, delete, install, remove, update

### Error Handling

- Form validation
- API error messages
- Failed job error display
- Network error handling

## Development Tips

### Adding a New Page

1. Create component in `apps/<client|server>/src/pages/`
2. Add route in `apps/<client|server>/src/App.tsx` (server: inside the
   `AppFrame` route, so it has the frame and a signed-in user)
3. Add navigation link: client `src/components/layout/Layout.tsx`, server
   `src/components/layout/AppHeader.tsx`

### Adding a New API Endpoint

1. Client: add a function to the file in `apps/client/src/api/`. Server: add
   it to the resource's module in `apps/server/src/api/`, typed with
   `components` and `operations` from `schema.gen.ts`, calling `request()`
2. Wrap it in a TanStack Query hook if needed
3. Use the hook in your component

### Adding a shadcn Component

```bash
# Install shadcn CLI (if not using manual approach)
# Or manually create component in packages/ui/src/components/ui/
```

## Troubleshooting

**Build Errors:**
- Ensure all type imports use `import type { ... }`
- Check Tailwind v4 compatibility

**API Connection Issues:**
- Verify backend is running on port 8460
- Check proxy configuration in `apps/<client|server>/vite.config.ts`
- Inspect browser console for CORS errors

**Authentication Issues:**
- For the server UI, sign out and in again so the identity provider issues a fresh
  token. Verify the `Authorization: Bearer` header and that the server's
  `auth.oidc_client_id` matches the token's `aud`.
- For the client UI, local access requires no login. Check the remote server
  connection in **Settings** when remote requests fail.

## Future Enhancements

- WebSocket support for real-time log streaming
- Environment templates
- Bulk operations
- Advanced filtering and search
- Environment health checks dashboard

## License

Same as parent Nebi project
