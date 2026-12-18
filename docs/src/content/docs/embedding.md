---
title: "Embedding Nebi"
---

The client UI that `nebi-web` serves can be shown inside another web application, in a frame, as JupyterLab does with jupyter-server-proxy. This page is for whoever sets that up: what `nebi-web` needs, what the host's proxy must do, the one message the framed UI sends, and what is defended and what is not.

Only `nebi-web` can be embedded. The desktop app's window and the [server UI](/ui/#the-server-ui) are never framed.

## How it works

`nebi-web` listens on `127.0.0.1` only, and every API request needs its session token. Embedded, it runs next to the host, on the same machine or in the same pod, behind the host's own authenticated reverse proxy:

- The browser talks only to the host. It holds the host's sign-in and no Nebi token or cookie, and the host's proxy decides who gets through.
- The proxy forwards each request under a path of its own, such as `/user/alice/nebi`, to `nebi-web`, and adds `Authorization: Bearer <session token>`, which it reads from `owner.json`. It changes no other header.
- `nebi-web` serves the UI and the API under that path, lets pages of the host's origin frame the UI, and refuses requests from pages of any other origin.

The token never reaches the browser: it is in no page, URL, cookie or message.

## The two settings

Without them, `nebi-web` serves at `/`, refuses to be framed, and answers only requests for its own address from its own pages. Each can be set alone, but a host needs both.

| Flag | Environment variable | Value |
| --- | --- | --- |
| `--base-path` | `NEBI_WEB_BASE_PATH` | The path the proxy serves `nebi-web` under, such as `/user/alice/nebi`: `/` and one or more segments, with no trailing `/`. A segment holds only letters, digits and `-`, `.`, `_`, `~` and `@`. |
| `--allowed-origin` | `NEBI_WEB_ALLOWED_ORIGINS` | A public origin the proxy serves `nebi-web` under, such as `https://hub.example.com`: a scheme, a host and an optional port, with no path. Repeat the flag for more; the variable takes them separated by commas. |

A flag wins over its variable. A value that does not have this form stops `nebi-web` with an error that says why.

```bash
nebi-web --port 8460 --base-path /user/alice/nebi --allowed-origin https://hub.example.com
```

```text title="Output"
Nebi is running. Open it in your browser:

    http://127.0.0.1:8460/user/alice/nebi/?token=...

Press Ctrl+C to stop.
```

With both set:

- **Everything is under the base path.** The UI and the API (`<base path>/api/v1`) are served there, and any other path is a `404`. The page knows the path, so its links, requests and downloads stay under it. The sign-in URL is under it too, and the session cookie it sets has that path.
- **Pages of an allowed origin can frame the UI.** The page's `Content-Security-Policy` has `frame-ancestors` with the allowed origins, in place of `'none'`, and `X-Frame-Options` is `SAMEORIGIN` in place of `DENY`.
- **Requests for the host are answered.** `nebi-web` answers a request whose `Host` is its own address or the host of an allowed origin, and refuses any other with `403 forbidden_host`.
- **Requests from other pages are refused.** Whatever its credential, a request that carries an `Origin` other than `nebi-web`'s own or an allowed one, or a `Sec-Fetch-Site` other than `same-origin` or `none`, gets `403 forbidden_origin`, for a read too. A request with the bearer header and neither, such as one from the `nebi` CLI, passes.
- **`GET /api/v1/capabilities` lists the allowed origins** in `allowed_origins`, for the framed UI.

No `Access-Control-Allow-Origin` header is ever sent: a page of another origin cannot read an answer.

## What the proxy must do

- **Forward the full path,** base path included: `nebi-web` serves nothing outside it.
- **Add `Authorization: Bearer <token>`** to every request, with the token from `owner.json`, read again for each request.
- **Change no other header.** `Host`, `Origin` and `Sec-Fetch-Site` must reach `nebi-web` as the browser sent them: they are how it tells the host's pages from other sites' pages. A proxy that sets `Origin` to a loopback value, as some setups for older Nebi versions do, makes every request look like one from Nebi itself.
- **Let only the user in.** The bearer header proves only that a request came through the proxy, so the proxy's own sign-in is what keeps others out.
- **Pass server-sent events through as they arrive,** for the live job log (`<base path>/api/v1/jobs/<id>/logs/stream`).

## owner.json

`nebi-web` makes a new session token each time it starts, and publishes it in `owner.json` in its data directory: `NEBI_DATA_DIR` when set, else `~/.local/share/nebi` on Linux, `~/Library/Application Support/nebi` on macOS and `%APPDATA%\nebi` on Windows. On Linux and macOS only its owner can read the file, so the proxy must run as the same user as `nebi-web`.

A host may rely on these fields:

| Field | Value |
| --- | --- |
| `token` | The session token, to send as `Authorization: Bearer <token>`. Empty while `nebi-web` is starting. |
| `address` | Where `nebi-web` listens, such as `127.0.0.1:8460`. Empty while it is starting. |
| `base_path` | The base path it serves under, such as `/user/alice/nebi`. Absent without one. |

The other fields are not for hosts and may change. `owner.json` is written again when `nebi-web` has started and is listening, and removed when it stops. So read it for each request: after a restart the token is new, and a request sent before the file names an address has no token and is refused with `401`. While another process holds the data directory, such as a `nebi` command that runs before `nebi-web` starts, `owner.json` describes that process and has no token.

## Example: JupyterLab with jupyter-server-proxy

This `jupyter_server_config.py` starts `nebi-web` with [jupyter-server-proxy](https://jupyter-server-proxy.readthedocs.io) at `<Jupyter base URL>nebi/`, such as `https://hub.example.com/user/alice/nebi/`, and adds its token to every request:

```python
import json
import os
from pathlib import Path

# Where nebi-web keeps owner.json: the data directory it is started with.
NEBI_DATA_DIR = Path(os.environ.get("NEBI_DATA_DIR", Path.home() / ".local/share/nebi"))
# The public origin JupyterLab is served on, such as https://hub.example.com.
JUPYTER_ORIGIN = os.environ["NEBI_JUPYTER_ORIGIN"]


def nebi_headers():
    """Called for each request: add nebi-web's session token, read anew
    from owner.json, as a bearer header. Every other header goes on as the
    browser sent it."""
    try:
        token = json.loads((NEBI_DATA_DIR / "owner.json").read_text())["token"]
    except (OSError, ValueError, KeyError):
        token = ""
    if not token:
        # nebi-web has not published its address yet: send no token, and
        # nebi-web refuses the request.
        return {}
    return {"Authorization": "Bearer " + token}


c.ServerProxy.servers = {
    "nebi": {
        "command": [
            "nebi-web",
            "--port", "{port}",
            "--base-path", "{base_url}nebi",
            "--allowed-origin", JUPYTER_ORIGIN,
        ],
        "environment": {"NEBI_DATA_DIR": str(NEBI_DATA_DIR)},
        # Send the full path: nebi-web serves under --base-path only.
        "absolute_url": True,
        "request_headers_override": nebi_headers,
        "timeout": 60,
        "launcher_entry": {"title": "Nebi"},
    },
}
```

- `request_headers_override` may be a function, which jupyter-server-proxy calls for each request it forwards. It forwards every other header of the browser's request as it came, and leaves the XSRF check to `nebi-web`.
- `"--base-path", "{base_url}nebi"` and `"absolute_url": True` keep the path the same on both sides: jupyter-server-proxy fills in Jupyter's base URL, such as `/user/alice/`.
- `NEBI_JUPYTER_ORIGIN` is the origin users open JupyterLab at. Set it where the single-user server is started, for example from the JupyterHub spawner's environment.
- A JupyterHub user name with a character outside letters, digits and `-`, `.`, `_`, `~` and `@` is escaped in Jupyter's base URL, and `nebi-web` refuses a base path with `%` in it.
- `nebi-web` prints its sign-in URL, with the token, on its output, which jupyter-server-proxy writes to Jupyter's log. Treat that log like `owner.json`.

This example was run with jupyter-server-proxy 4.6.1 and jupyter_server 2.21.2, with a page of the same origin framing the UI: the UI loaded under `/nebi/`, a project created through the proxy reached the frame's parent as `nebi:job-completed`, and a request with another `Origin` was refused. It was not run in JupyterLab or behind JupyterHub, whose own proxy sits in front of jupyter-server-proxy and must also pass `Host` and `Origin` on unchanged, and live log streaming through jupyter-server-proxy was not checked. Check both before you rely on it. Nebi's own end-to-end tests run the UI behind a stand-in proxy (`frontend/e2e-client/embedding-host.ts`), not behind jupyter-server-proxy.

## The message to the host page

The framed UI sends one message, and listens for none. It sends it only when the page is framed and `nebi-web` has at least one allowed origin.

When a job completes, the UI posts this to `window.parent`, once for each allowed origin, with that origin as the target, never `*`. A parent of any other origin receives nothing.

```json
{
  "type": "nebi:job-completed",
  "jobType": "install",
  "status": "completed",
  "projectId": "4ac6babd-bbe0-42ff-a0fa-438d87e612b4"
}
```

| Field | Value |
| --- | --- |
| `type` | Always `nebi:job-completed`. |
| `jobType` | The job's type in the client API: `create`, `create_version`, `install`, `uninstall`, `delete_files`, `publish`, `unpublish`, `registry_import`, `server_import`, `push`, `pull`, `rebase` or `reset_to_server`. |
| `status` | Always `completed`. A job that failed or was cancelled sends nothing. |
| `projectId` | The ID of the project the job worked on, as in the client API. |

The message carries IDs and types only: no path, name, log line or credential.

- **Every job counts, whoever started it:** the UI in the frame, the host through the API, or the `nebi` CLI.
- **It comes from polling.** The UI reads the job list every 10 seconds, and every second while a job runs, so a message can come up to 10 seconds after a job the UI did not start ends. It reads only while the page is visible: a job that ends while the frame is hidden is reported after it is visible again.
- **Jobs that ended before the page loaded are not reported.** The first job list the page reads is its starting point.

A host listens for it like this:

```js
window.addEventListener('message', (event) => {
  if (event.origin !== window.location.origin) return;
  if (event.data?.type !== 'nebi:job-completed') return;
  refreshKernels(event.data.projectId); // the host's own reaction
});
```

For anything else the host calls the client API itself, through the same proxy path, such as `GET <base path>/api/v1/projects` or `GET <base path>/api/v1/jobs/<id>`, from its own pages. `GET <base path>/api/v1/version` needs no token. The API is the contract: nothing can be asked of Nebi through `postMessage`. To open a screen, point the frame at its URL, such as `<base path>/projects/<id>` or `<base path>/jobs`.

## What allowing an origin means

Allowing an origin trusts every page of it. A page of an allowed origin can frame the UI and, through the proxy, call the API with everything the user can do in Nebi: create, install and delete projects, push, publish, and use the server connection and the registry credentials stored on that machine. There is no smaller permission. Allow only the origin the host itself serves its pages from.

What `nebi-web` defends, embedded or not:

- **Other users and programs on the machine** cannot use the API: they do not have the token.
- **Pages of other sites** cannot use the API, also through DNS rebinding: `Host`, `Origin`, `Sec-Fetch-Site` and the token stop them.
- **Pages of other sites** cannot frame the UI to trick a click: `frame-ancestors` names the allowed origins only.
- **A page of another site** cannot send a request through the host's proxy, even though the browser adds the host's cookies and the proxy adds the token: its `Origin` or `Sec-Fetch-Site` gives it away. The proxy itself checks nothing of this.
- **The token** is in no URL behind the proxy, never reaches the browser, and is never logged by `nebi-web`. It is in `owner.json`, and in the sign-in URL `nebi-web` prints when it starts.

What it does not defend:

- **A page of an allowed origin** that misuses the API. That is what allowing an origin means.
- **Users who share one origin.** On a JupyterHub where every user's server is under the same origin, such as `https://hub.example.com/user/alice/` and `/user/bob/`, Bob's pages are of the same origin as Alice's frame, and nothing in a request tells them apart. A token in the page would not help: a page of the same origin can read it. JupyterHub's answer is a subdomain for each user (`c.JupyterHub.subdomain_host`), which gives each user an origin of their own; allow that origin.

## Connecting to a team server without a second sign-in

A host that has already signed the user in, such as JupyterHub with the same identity provider as the team server, can connect the user's Nebi to the team server for them, so they are not asked to sign in again.

1. Get an access token for the user that the team server accepts: its issuer is the server's `auth.oidc_issuer_url` and its `aud` claim holds the server's `auth.oidc_client_id`.
2. Connect with it before the user opens Nebi: `nebi server connect https://nebi.example.com --token-stdin`, with the token on standard input. `nebi` and `nebi-web` share the data directory, so the connection is the one the UI shows.
3. Set `NEBI_SERVER_TOKEN_HELPER` for `nebi-web` and for every `nebi` command to a program that prints a new access token for the same user on its standard output.

Nebi cannot refresh a token it was handed: it holds no refresh token for it. With `NEBI_SERVER_TOKEN_HELPER` set, it runs the program when the token is about to expire or the server refuses it, and goes on with the token the program prints. Without it, the connection reads as expired when the token does, typically after a few minutes.

The value is the program alone, a path or a name on `PATH`, with no arguments. It runs with the environment of the Nebi process and has 30 seconds to answer. An exit status other than zero, or no output, marks the connection as expired until a later run succeeds; the first line of its standard error is in the error Nebi reports.

On a machine with no keyring, as in a container, set `NEBI_SECRETS_KEY` too, or Nebi has nowhere to store the token.

## Moving from `nebi serve`

Older releases were embedded with `nebi serve` in local mode. `nebi-web` replaces it:

| With `nebi serve` | With `nebi-web` |
| --- | --- |
| `nebi serve --port {port}`, `NEBI_MODE=local` | `nebi-web --port {port}`. There is no mode. |
| `NEBI_SERVER_BASE_PATH` | `--base-path` or `NEBI_WEB_BASE_PATH` |
| `NEBI_SERVER_ALLOWED_ORIGINS` | `--allowed-origin` or `NEBI_WEB_ALLOWED_ORIGINS` |
| `Host` and `Origin` overwritten in the proxy | Not overwritten |
| No credential | `Authorization: Bearer <token>`, added by the proxy from `owner.json` |
| `nebi:job-completed` from the frame | The same message, with the job types of the client API |
| API calls to `/workspaces/...` | The client API: `/projects/...`, `/jobs` |
