---
title: "Team CLI Workflows"
---

This page covers working with a Nebi server to share projects with your team. Every command and flag is in the [CLI reference](/cli-reference/).

## Prerequisite: Nebi server

If you don't have a server for your team or organization yet, see [Server Setup](/server-setup/).

## Connect to a Server

Before syncing projects, connect this machine to your Nebi server. You only need to do this once: the CLI, `nebi-web` and the desktop app share the connection.

```bash
nebi server connect https://nebi.company.com
```

For a server with an identity provider, the command prints a page and a code, opens the page in a browser when it can, and waits until you approve the sign-in there. The connection is refreshed automatically.

In automation, pass an access token from the server's identity provider on stdin instead. Such a token is not refreshed:

```bash
echo "$ACCESS_TOKEN" | nebi server connect https://nebi.company.com --token-stdin
```

A development server with `auth.type: dummy` (see [Server Setup](/server-setup/#the-dummy-authenticator-for-development-and-testing)) signs in no one: name the user with `--user`, and each of their groups with `--group`:

```bash
nebi server connect http://localhost:8460 --user alice
```

```text title="Output"
Connected to http://localhost:8460, signed in as alice
```

`nebi server status` shows the connection, and `nebi server disconnect` removes it.

## Push and Pull

A project's versions are one chain: each new version is recorded on the latest. **Push** sends the versions the server does not have, and the tags changed here. **Pull** fetches the server's versions this machine does not have. Neither changes a file in the project directory.

```bash
# Push the project's versions; the first push creates the server project and links it
nebi push my-project
```

```text title="Output"
Pushing the versions of project my-project
created project my-project on localhost:8460 with version 1dee3b1
pushed version da298d7 (1 of 1)
set tag v1.0 on version 1dee3b1
set tag v2.0 on version da298d7
Created the server project and pushed 2 versions of project my-project to http://localhost:8460, server project my-project
Put tag v1.0 on version 1dee3b1 on the server
Put tag v2.0 on version da298d7 on the server
```

```bash
# Pull the server's new versions, then install the latest
nebi pull my-project
nebi project install my-project --version latest
```

Run in a project's directory, both can leave out the project name.

## When Someone Pushed First

When the server has versions this machine does not, a push is refused and the command prints them:

```text title="Output of nebi push"
The server has versions this machine does not have:
  f068920  pushed by alice on 2026-12-15 13:05:27: Add requests
           added requests >=2.34.2,<3
Error: push failed: the server has 1 version this machine does not have, and takes only versions that build on its latest; run 'nebi rebase my-project' to record the unpushed versions again on top of them, then push, or 'nebi pull my-project --discard-unpushed' to discard the unpushed versions and take the server's
```

`nebi rebase` records the unpushed versions again on top of the server's, after which they can be pushed:

```bash
nebi rebase
nebi push
```

```text title="Output of nebi rebase"
Rebasing the unpushed versions of project my-project
recorded version f068920, pushed by alice
rebased version c70e444 as a564b33
moved 1 version onto version f068920; push to send them
Recorded version c70e444 again as a564b33
Rebased 1 version of project my-project; run 'nebi push my-project' to push them
```

`nebi pull --discard-unpushed` drops the unpushed versions instead, and takes the server's.

## Status

See where a project is relative to the server: the versions that are not on the server, the server's versions that are not here, and the tags that are not in sync. `--refresh` reads the server first:

```bash
nebi status --refresh my-project
```

```text title="Output"
Project:      my-project
Server:       http://localhost:8460, project my-project
State:        diverged from the server
Server read:  2026-12-15 13:05:27

1 version on this machine is not on the server.

The server has versions this machine does not have:
  f068920  pushed by alice on 2026-12-15 13:05:27: Add requests
           added requests >=2.34.2,<3
The unpushed versions are not based on the server's latest version: run 'nebi rebase my-project' to record them again on top of it, or 'nebi pull my-project --discard-unpushed' to discard them and take the server's.
```

`nebi project version list` lists a project's versions with where each one is relative to the server, and `nebi project tags` its tags.

## Server Projects

```bash
# List the projects shared with you on the server; --refresh reads the list again
nebi server project list --refresh

# Show one
nebi server project show my-project

# Import one as a new local project, linked to it
nebi import --from-server my-project --install
```

```text title="Output of nebi server project list"
NAME        OWNERS  ROLE   LATEST   DESCRIPTION  PUSHED                        LOCAL PROJECTS
my-project  alice   Owner  da298d7  Add pandas   2026-12-15 13:05:21 by alice  my-project
```

`nebi server link list <project>` shows which server project a local project is linked to. No command deletes a project on the server, and `nebi project delete` deletes the local project only. Its owners and server admins can delete it in the [server UI](/ui/#the-server-ui), with **Delete from server…**.

## Share a Project

A user or a group has one of three roles on a server project: **Owner** (`owner`), **Can edit** (`edit`) or **Can view** (`view`). Owners and server admins change who has access, and a project always keeps an Owner, a user or a group:

```bash
# Give bob Can edit, and the group data-team Can view
nebi server project access set my-project bob edit
nebi server project access set my-project data-team view --group

# See who has access
nebi server project access list my-project
```

```text title="Output"
Gave the user bob Can edit on server project my-project.
NAME   KIND  ROLE      GIVEN BY  GIVEN
alice  user  Owner     alice     2026-12-15 13:05:21
bob    user  Can edit  alice     2026-12-15 13:05:22
Your role on server project my-project: Owner. You can change who has access.
```

A user is found once they have signed in to the server, and a group once a sign-in listed it. `nebi server project access remove my-project bob` removes a role, after asking; in a script, add `--force`.

## Compare Versions

`nebi project version compare` compares two versions of a project. Either can be a version that is only on the server, named by its ID or a server tag, once `nebi status --refresh` has read the server; nothing is pulled:

```bash
nebi project version compare my-project v2.0 v3.0 --requested
```

```text title="Output"
Base: da298d7f05053db77d11a155d48ad4619f75f83c3c3a52356418c08e2655bfac
To:   1a86c284ba6e97cfe64ac61bf085ab39d0cebd8f7f2b94e7509fc93ca442df74

Requested packages: 1 added, 0 removed, 0 changed, 3 unchanged
CHANGE  PACKAGE          KIND   BASE  TO
added   matplotlib-base  conda  -     >=3.11.2,<4
```

Without `--requested` it also shows the packages each `pixi.lock` pins, for each platform. See [Local CLI Workflows](/cli-local/#compare-versions).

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
