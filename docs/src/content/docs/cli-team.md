---
title: "Team CLI Workflows"
---

This page covers working with a Nebi server to share projects with your team.

## Prerequisite: Nebi server

If you don't have a server for your team or organization yet, see [Server Setup](/server-setup/).

## Connect to a Server

Before syncing projects, connect this machine to your Nebi server. You only need to do this once: the CLI, `nebi-web` and the desktop app share the connection.

```bash
nebi server connect https://nebi.company.com
```

For a server that needs a sign-in, the command prints a page and a code, opens the page in a browser when it can, and waits until you approve the sign-in there. The connection is refreshed automatically.

In automation, pass an access token from the server's identity provider on stdin instead. Such a token is not refreshed:

```bash
echo "$ACCESS_TOKEN" | nebi server connect https://nebi.company.com --token-stdin
```

`nebi server status` shows the connection, and `nebi server disconnect` removes it.

## Push and Pull

A project's versions are one chain: each new version is recorded on the latest. **Push** sends the versions the server does not have, and the tags changed here. **Pull** fetches the server's versions this machine does not have. Neither changes a file in the project directory.

```bash
# Push a project; the first push creates the server project and links it
nebi push my-project

# Pull the server's new versions, then install the latest
nebi pull my-project
nebi project install my-project --version latest
```

Run in a project's directory, both can leave out the project name.

When the server has versions this machine does not, a push is refused and the command prints them. `nebi rebase` records the unpushed versions again on top of the server's, after which they can be pushed; `nebi pull --discard-unpushed` drops them and takes the server's.

## Server Projects

```bash
# List the projects you can view on the server
nebi server project list

# Show one
nebi server project show my-data-project

# Import one as a new local project, linked to it
nebi import --from-server my-data-project
```

`nebi project tags` lists a project's tags, and `nebi project version list` its versions, with where each one is relative to the server.

No command deletes a project on the server. `nebi project delete` deletes the local project only.

## Status

See where a project is relative to the server: the versions that are not on the server, the server's versions that are not here, and the tags that are not in sync:

```bash
nebi status my-data-project
```

## Compare Versions

The CLI has no compare command yet. To see what changed between two versions, compare their `pixi.toml`:

```bash
diff <(nebi project version show v1.0 my-project --manifest) <(nebi project version show v2.0 my-project --manifest)
```

`--lock` prints the `pixi.lock` of a version, and `--spec` its platforms, channels and packages.

## Publish to an OCI Registry

Publishing is done from this machine, with the registry credentials stored here: the server publishes nothing. See [Registry Setup](/registry-setup/) to add a registry:

```bash
nebi registry add --name ghcr --url ghcr.io/myorg --username me
```

The password is asked for on a terminal, or read from stdin with `--password-stdin`.

Then publish a recorded version. Without `--version`, the latest is published:

```bash
nebi publish my-project --registry ghcr
nebi publish my-project --registry ghcr --repo myorg/myenv --tag v1.0.0
```

The default reference is `<namespace>/<project name>:<short version ID>`. A push sends the records of where versions were published to the server, so the team sees them.
