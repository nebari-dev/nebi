---
title: "Nebi Server"
---

The Nebi server (`nebi-server`) is where a team keeps its Nebi projects: clients push versions to it and pull them from it, and it decides who can see and change each project.

The server serves its HTTP API under `/api/v1`, described by the OpenAPI spec at `/api/v1/openapi.yaml` on any running server, and its web UI at every other path. Clients connect with `nebi server connect`, push and pull versions, and share projects, as [Team CLI Workflows](/cli-team/) shows. The `nebi` CLI of earlier releases cannot talk to it.

This page covers how to run and configure it.

<!-- TODO: Embed video walkthrough of server UI, created with https://github.com/nebari-dev/nebi-video-demo-automation. Update the link in the following iframe. -->

<!-- <iframe width="560" height="315" src="" title="YouTube video player" frameborder="0" allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share" referrerpolicy="strict-origin-when-cross-origin" allowfullscreen></iframe> -->

## Authentication

Nebi does not manage users or passwords. A team server delegates authentication to an OpenID Connect (OIDC) identity provider such as Keycloak, and accepts the access tokens that provider issues:

- The **clients** (the CLI and the desktop app) use the OAuth device authorization grant and refresh their tokens automatically.
- The **server** only validates tokens (signature, issuer, audience and expiry) and issues none itself: it has no login endpoint, session or cookie. Users are created in Nebi the first time they sign in, matched only by the token's issuer and subject, and their groups and admin role follow the identity provider.

Configure the provider with these settings (config file keys under `auth:`, or the environment variables shown):

| Setting | Environment variable | Description |
| --- | --- | --- |
| `type` | `NEBI_AUTH_TYPE` | `oidc` (default), or `dummy` for development and testing only (see below) |
| `oidc_issuer_url` | `NEBI_AUTH_OIDC_ISSUER_URL` | Issuer URL; must match the `iss` claim of access tokens |
| `oidc_client_id` | `NEBI_AUTH_OIDC_CLIENT_ID` | Public client the clients sign in with; access tokens must list it in `aud` |
| `oidc_scopes` | `NEBI_AUTH_OIDC_SCOPES` | Comma-separated scopes clients request (default `openid,profile,email`). Add `groups` for providers that only put the `groups` claim in tokens when it is requested, such as Dex or Okta |
| `oidc_admin_groups` | `NEBI_AUTH_OIDC_ADMIN_GROUPS` | Comma-separated identity-provider groups whose members are Nebi admins (default `admin`). An admin can read, push to and delete every project on the server. It applies to `dummy` too |
| `oidc_discovery_url` | `NEBI_AUTH_OIDC_DISCOVERY_URL` | Optional: where Nebi fetches the provider configuration when the issuer URL is not reachable from the server (for example an in-cluster Keycloak service) |

With `oidc`, the server does not start without an issuer URL and a client ID. It starts when the identity provider is down, and answers every request that needs a token with `503 identity_provider_unavailable` until it has reached the provider.

The client in the identity provider must:

- be a **public** client (no secret) with the authorization code flow, PKCE (`S256`) and the device authorization grant enabled
- for the server's web UI: allow the redirect URI `https://<nebi-host>/auth/callback`, the post-logout redirect URI `https://<nebi-host>/login`, and the web origin `https://<nebi-host>`, each with `server.base_path` after the host when one is set. The browser signs in at the provider itself and calls its token endpoint directly: the UI's content security policy allows requests to the issuer URL's origin and, once the server has read the provider's discovery document, to the origin of the token endpoint it names, and to no other. The page keeps its tokens in memory only
- issue **JWT access tokens** that carry the client ID in `aud` and the user's groups in a `groups` claim (a list of group names). In Keycloak, add an *Audience* mapper for the client and a *Group Membership* mapper with *Add to access token* enabled.
- allow the `offline_access` scope, so CLI and desktop logins get a refresh token that outlives the browser session

The [Docker Compose deployment](#docker-compose-deployment) below sets all of this up.

### The dummy authenticator, for development and testing

`NEBI_AUTH_TYPE=dummy` runs a server with several users and no identity provider. A request carries any JWT with a `user` claim, and the server believes it: it checks no signature, algorithm, issuer, audience or expiry. The `user` claim, trimmed and lowercased, is the caller, and its `groups` and `email` claims are read when present, so `auth.oidc_admin_groups` decides who is an admin, as with `oidc`. A request with no such token is a `401`.

Anyone who can reach such a server can act as any user, admins included. Use it for development and testing only, never for a deployment or an evaluation. The server logs a warning when it starts this way, whatever `log.level` is.

```bash
export NEBI_AUTH_TYPE=dummy
export NEBI_AUTH_OIDC_ADMIN_GROUPS=admin
```

The CLI makes the token: `nebi server connect <url> --user alice` connects as `alice` (the OS user name when `--user` is not given), and `--group admin`, which can be repeated, puts the user in a group. The server's web UI asks for a username and group names instead. Any other client sends a token such as `eyJhbGciOiJub25lIn0.eyJ1c2VyIjoiYWxpY2UifQ.`, an unsigned JWT whose payload is `{"user": "alice"}`.

To try a dummy server on your machine, put this in a `config.yaml` in an empty directory, run `nebi-server` there, and connect:

```yaml
server:
  host: 127.0.0.1
  port: 8460
database:
  driver: sqlite
  dsn: ./nebi.db
auth:
  type: dummy
  oidc_admin_groups: admin
```

```bash
nebi server connect http://127.0.0.1:8460 --user alice --group admin
```

```text title="Output"
Connected to http://127.0.0.1:8460, signed in as alice
```

The value that turned authentication off in earlier versions is gone: a server configured with it does not start.

## Running the Server

Start the server:

```bash
nebi-server
```

By default (`--host` unset), `nebi-server` binds all interfaces on port `8460` for team deployments.

To use a different port:

```bash
nebi-server --port 9000
```

To explicitly bind a host/interface, use `--host` (or `NEBI_SERVER_HOST`):

```bash
nebi-server --host 127.0.0.1 --port 8460
```

On `SIGINT` or `SIGTERM` the server stops taking requests and lets the running ones finish, for up to 30 seconds.

## Configuration

The server reads `config.yaml` from its working directory, or else `/etc/nebi/config.yaml`. An environment variable overrides each key: `NEBI_` and the key in upper case with `.` as `_`, such as `NEBI_DATABASE_DSN` for `database.dsn`. The `--host` and `--port` flags override both. `config.yaml.example` in the repository lists every key.

| Key | Default | Description |
| --- | --- | --- |
| `server.host` | every interface | Address to listen on |
| `server.port` | `8460` | Port to listen on |
| `server.base_path` | none | Prefix of every route, for a server behind a proxy: the API is then under `<base_path>/api/v1` and the web UI under `<base_path>/` |
| `server.read_timeout_seconds` | derived | Time to read a whole request; derived from `limits.request_body_bytes` (at least 30 seconds) when not set, `0` turns it off |
| `database.driver` | `sqlite` | `sqlite` or `postgres` |
| `database.dsn` | `./nebi.db` | For SQLite the path of the database file, for Postgres a connection string |
| `database.max_open_conns`, `database.max_idle_conns`, `database.conn_max_lifetime` | `100`, `10`, `60` | The Postgres connection pool (the lifetime is in minutes) |
| `auth.*` | | See [Authentication](#authentication) |
| `log.format`, `log.level` | `text`, `info` | `text` or `json`; `debug`, `info`, `warn` or `error` |
| `limits.request_body_bytes` | `20971520` (20 MiB) | The largest request body; a larger one is refused with `413 body_too_large` |

The server reads no other key, and a configuration file that still sets keys of earlier versions (such as `worker`, `storage`, `registries`, `server.mode`, `encryption_key` or other `limits`) starts as before. A value that is not valid stops the start with an error that names the key and its variable.

The server needs a **new, empty database**. It creates its tables when it starts, and refuses to start, changing nothing, on a database that an earlier Nebi server used.

## Docker Compose Deployment

`docker-compose.yml` in the repository runs a complete team deployment for small teams without an existing identity provider: Nebi, Keycloak as the identity provider, Postgres (one database each for Keycloak and Nebi), and Traefik terminating TLS.

- `https://<NEBI_DOMAIN>` serves Nebi.
- `https://<KEYCLOAK_DOMAIN>` serves Keycloak with the realm `nebi`, a preconfigured `nebi` client, and a `nebi-admin` group.

On a host with DNS records for both domains (certificates come from Let's Encrypt):

```bash
cp docker/compose.env.example .env.compose   # fill in the domains and secrets
docker compose --env-file .env.compose up -d
```

On a laptop, use `*.localhost` domains and a throwaway certificate authority instead:

```bash
docker/gen-local-certs.sh                    # then trust docker/certs/ca.crt
# in .env.compose: NEBI_DOMAIN=nebi.nebi.localhost, KEYCLOAK_DOMAIN=auth.nebi.localhost
docker compose -f docker-compose.yml -f docker/local.override.yml --env-file .env.compose up -d
```

Then create users in the Keycloak admin console (`https://<KEYCLOAK_DOMAIN>/admin/`, realm `nebi`) and add admins to the `nebi-admin` group. Group membership changes reach Nebi within a few minutes, the next time a user's access token is renewed.

For a single-user browser UI on your own machine, use `nebi-web` instead. It runs the client UI on `127.0.0.1` only and prints a one-time sign-in URL to open.

## API Documentation

The server's OpenAPI spec is at `/api/v1/openapi.yaml`, for example `http://localhost:8460/api/v1/openapi.yaml`. Errors have the body `{"error": {"code", "message", "details"}}`, where `code` is stable and `message` is for people.

## Groups

Groups come from the identity provider. Each access token's `groups` claim (a list of group names; Keycloak's leading `/` is stripped) is applied when Nebi first sees the token, and again at least every five minutes:

- For each name in the claim, a group is created in Nebi (if missing) and the user is added to it.
- Memberships in groups that are no longer in the claim are removed.
- The user is an admin exactly when one of their groups is listed in `oidc_admin_groups`.

Groups with zero members are kept so existing project shares survive temporary churn. Group membership is managed only in the identity provider.

## Upgrading from an Earlier Server

The reworked server keeps nothing of an earlier one:

- It needs a new, empty database, and refuses one an earlier server used. Nothing is migrated: users sign in again and push their projects' versions again.
- The endpoints of earlier servers are gone, and so is the Swagger UI at `/docs`. The `nebi` CLI of earlier versions cannot talk to it.
- It runs no background jobs, holds no registry credentials and reads no registries from its configuration: registries are configured in each client.
- It no longer reads `worker.*`, `storage.*`, `pixi_path`, `registries.*`, `server.mode`, `encryption_key` or any key under `limits` except `request_body_bytes`.
- It sends no `Access-Control-Allow-Origin` header.
- Users of earlier password-login versions sign in through the identity provider; `ADMIN_USERNAME`, `ADMIN_PASSWORD`, `auth.type: basic`, `auth.oidc_client_secret`, `auth.oidc_redirect_url`, `auth.proxy_admin_groups` (now `auth.oidc_admin_groups`), `auth.proxy_default_role`, `auth.device_flow_client_id` and `auth.authorization_stale_after_mins` are not supported.

## What's Next

- Connect, push and pull versions, and share projects: [Team CLI Workflows](/cli-team/)
- Read the server's API in its OpenAPI spec, at `/api/v1/openapi.yaml` on the running server
- Set up the registries your team publishes to in [Registry Setup](/registry-setup/)
