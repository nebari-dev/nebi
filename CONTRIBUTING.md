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
make swagger        # Generate the client API spec, and the server API code and UI types
```

### Desktop App

Nebi includes a desktop application built with [Wails](https://wails.io/).

**Prerequisites:**
- Go 1.26+
- Node.js 22+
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
├── cmd/nebi-cli/         # CLI client entry point
├── cmd/nebi-server/      # Team server entry point
├── cmd/nebi-web/         # Local web entry point
├── internal/
│   ├── client/           # The client: composition roots, client API, SDKs, UI
│   ├── server/           # The team server: composition root (Run)
│   │   ├── api/          # Router, middleware, sign-in, openapi.yaml
│   │   └── core/         # Models, migration, roles, audit log
│   ├── artifact/         # What the client and the server share
│   ├── auth/, rbac/, models/, audit/   # Kept only for the old CLI
│   ├── cliclient/        # The old CLI's HTTP client
│   ├── store/            # The old CLI's local index, config, and credentials
│   └── pixi/             # Pixi CLI integration
└── frontend/             # React web UI
```
