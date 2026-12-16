# Contributing to Nebi

## Development

### Running the Server Locally

To develop or test the Nebi server on your machine, install the required tools and start the dev environment:

```bash
# Install development tools
make install-tools

# Run with hot reload (frontend + backend)
# Frontend dependencies will be automatically installed if needed
make dev
```

This will start the client, as `nebi-web` and the desktop app run it:

- **Frontend dev server** at http://localhost:8461 (with hot reload)
- **`nebi-web`**, the client API, at http://127.0.0.1:8460 (with hot reload)

> **Tip**: Access the app at http://localhost:8461 for the best development experience with instant hot reload of frontend changes!

To work on the team server, run it and its UI with hot reload:

```bash
make dev-server
```

The server UI is at http://localhost:8461, from Vite, which proxies `/api` to `nebi-server`. The API listens at http://localhost:8460/api/v1, with its OpenAPI spec at `/api/v1/openapi.yaml`. A built `nebi-server` serves the UI itself, at every path outside `/api/v1`.

**Authentication:**
The checked-in `config.yaml` runs the dev server with `auth.type: dummy`: a request carries any JWT with a `user` claim, and the server believes it without verifying anything. Connect as any user with `nebi server connect http://localhost:8460 --user <name>`, and add `--group admin` to be an admin (the `admin` group is in `auth.oidc_admin_groups`). The server UI's sign-in screen asks for the same: a username, and group names. Anyone who can reach such a server can act as any user, so `dummy` is for development and testing only, never for a deployment. To develop against a real identity provider, start the Keycloak stack from `docker-compose.yml` (see [Server Setup](docs/src/content/docs/server-setup.md#docker-compose-deployment)) and point the dev server at it with the `NEBI_AUTH_*` variables in `.env.example`. The server needs a new, empty database: delete a `nebi.db` an earlier server left in the repository root.

### Make Targets

```bash
make help           # Show all targets
make dev            # Run the client UI and nebi-web with hot reload
make dev-server     # Run the server UI and nebi-server with hot reload
make build          # Build CLI, server, and local web binaries
make test           # Run tests
make swagger        # Generate the client API spec, the server API code, and both UIs' API types (needs npm ci in frontend/)
make docs-cli       # Generate the CLI reference page from the commands' help texts
```

The CLI reference, `docs/src/content/docs/cli-reference.md`, is generated from the help texts of the `nebi` commands in `internal/client/cli`. After you change a command, a flag or a help text, run `make docs-cli` and commit the page: CI and `go test ./cmd/nebi-cli/gendocs` fail when it is stale. To work on the docs site, run `npm ci` and `npm run dev` in `docs/`; `npm run build` builds it and checks its links.

### Desktop App

Nebi includes a desktop application built with [Wails](https://wails.io/).

**Prerequisites:**
- Go 1.26+
- Node.js 22 (22.22.2 or newer), 24 (24.15 or newer) or 26+
- [Wails CLI](https://wails.io/docs/gettingstarted/installation)

```bash
# Install wails CLI
go install github.com/wailsapp/wails/v2/cmd/wails@latest

# Ensure Go bin is in PATH (add to ~/.zshrc or ~/.bashrc for persistence)
export PATH="$PATH:$(go env GOPATH)/bin"

# Run in development mode (with hot reload)
wails dev

# Build for production
wails build
```

**Platform-specific notes:**

- **Linux (Ubuntu 24.04+):** Requires webkit2gtk-4.1 and the `webkit2_41` build tag:
  ```bash
  sudo apt-get install libgtk-3-dev libwebkit2gtk-4.1-dev
  wails build -tags webkit2_41
  ```

- **macOS:** No additional dependencies required.

- **Windows:** No additional dependencies required.

The built application will be in `build/bin/`.

## Project Structure

```
nebi/
├── main.go               # Desktop app entry point (Wails)
├── cmd/nebi-cli/         # CLI entry point: runs internal/client/cli
│   └── gendocs/          # Writes the CLI reference page (make docs-cli)
├── cmd/nebi-server/      # Team server entry point
├── cmd/nebi-web/         # Local web entry point
├── internal/
│   ├── client/           # The client
│   │   ├── cli/          # The nebi commands
│   │   ├── api/, server/ # The client API: its contract and its HTTP server
│   │   ├── apiconv/      # Converts the SDK's types to the client API's
│   │   ├── sdk/          # local/ projects, registry/, server/ connection, exec/ runs pixi
│   │   ├── jobs/         # Background jobs
│   │   ├── secrets/      # Registry passwords and server tokens
│   │   ├── ui/           # Serves the client UI
│   │   └── boot/, setup/, web/, desktop/   # Startup and the composition roots
│   ├── server/           # The team server: composition root (Run)
│   │   ├── api/          # Router, middleware, token checks, openapi.yaml; apigen/ is generated
│   │   ├── core/         # Models, migration, roles and sharing, audit log
│   │   ├── servertest/   # Starts the real server in-process for tests
│   │   └── ui/           # Serves the server UI
│   ├── artifact/         # What the client and the server share
│   ├── auth/authtest/    # An OIDC provider for tests
│   ├── oidcclient/       # The client side of the OIDC sign-in
│   ├── datadir/          # The data directory the CLI and the app share
│   ├── frontend/         # Embeds the built client and server UIs
│   ├── pixi/             # Pixi CLI integration
│   └── contenthash/, limits/, process/   # Small shared helpers
├── frontend/             # React apps: apps/client, apps/server, packages/ui
└── docs/                 # The documentation site (Astro Starlight)
```
