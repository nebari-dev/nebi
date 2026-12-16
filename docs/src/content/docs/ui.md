---
title: "Nebi UI"
---

Nebi has two web interfaces:

- **The client UI** manages the projects on your machine. It is the window of the desktop app, and what `nebi-web` serves to your browser. It works on the same projects, registries and server connection as the `nebi` CLI.
- **The server UI** is served by a [Nebi server](/server-setup/). It lists the server's projects and manages who has access to them. It imports, installs and publishes nothing.

## Open the client UI

Start the desktop app (see [Installation](/installation/)), or run `nebi-web` and open the address it prints:

```bash
nebi-web
```

```text title="Output"
Nebi is running. Open it in your browser:

    http://127.0.0.1:8460/?token=...

Press Ctrl+C to stop.
```

`nebi-web` listens on `127.0.0.1` only. The address holds a one-time token: opening it signs the browser in, and the token leaves the address bar. When `nebi-web` restarts, an open tab says "This session has ended": open the new address it printed. `--port` serves it on another port. To show the client UI inside another web application, such as JupyterLab, see [Embedding Nebi](/embedding/).

Only one desktop app or `nebi-web` runs for a data directory at a time. A second one prints the running one's address and exits, and `nebi` commands send their work to the one that runs.

The top bar has **Projects**, **Server**, **Registries** and **Jobs**. On the right are the server you are connected to, **Help** and the theme.

## Projects

![The projects list](/img/ui-projects-list.png)

The **Projects** page lists the projects on this machine, with the installed version, its size on disk, and for a project linked to a server, the **Server project** it is linked to and its **Server status**. **Needs attention** means the project's versions split from the server's, the server project was deleted or your access was removed, or a tag differs from the server's: the tooltip says which. Search and sort apply while the window is open.

The **Environment** column installs and uninstalls. When a version newer than the installed one exists, it offers **Install latest**. After you install an older version on purpose, it offers **Uninstall** again until a newer version than the newest one at that time arrives. The row menu opens or deletes the project.

### Create a project

**New project** opens a form: a name, the folder (blank uses `~/nebi-projects/<name>`), the platforms pixi solves for, the packages, and the description and tags of the first version. The description is required. **Open in TOML editor** edits the same project as a `pixi.toml`, and the arrow next to **New project** offers **Create from pixi.toml** and **Create from GUI**. **Create** solves the environment and records the first version; **Create and install** also installs it. Leaving a form with changes asks first.

## A project and its versions

![A project page](/img/ui-project-page.png)

A project page shows the project's folder (with a button to copy the path) and, on the left, its versions, newest first, with their tags, who made each one and when, and its short ID. A version is named by its description and short ID, such as "Add pandas" (a97c55a). The selected version shows:

- **Install** or **Uninstall**. One version is installed at a time; installing another replaces it.
- **Create new version**: start from this version, change its platforms and packages in the form or the TOML editor, describe it and save it. The new version goes on top of the newest.
- **Compare**, **Publish**, and **Delete version**.
- **Edit tags**: add a tag, move one from another version, or remove one. `latest` always marks the newest version.
- **Environment specification**: its channels, platforms and packages, the ones `pixi.toml` asks for (**Specified**) and every package `pixi.lock` pins (**All Resolved**). **Files** shows `pixi.toml` and `pixi.lock`, and downloads both as a zip.

When the `pixi.toml` or `pixi.lock` in the project folder was changed outside Nebi, a banner offers **Save as a version**.

With a server connected, the toolbar has **Push to server** on a version that is not on the server yet, and a linked project's header has **Pull**, **Unlink from server** and **Share**. See [Server](#server).

### Compare two versions

![Comparing two versions](/img/ui-compare.png)

**Compare** shows what one version has that another does not: the packages each `pixi.toml` asks for, and for one platform at a time, the packages each `pixi.lock` pins, with the change in download size. Either side can be a version that is only on the server. It is the screen of `nebi project version compare`.

## Jobs

Creating, installing, importing, pushing, pulling and publishing run as jobs on this machine. A job you start shows as a notice that stays while you move between pages, with **Cancel** while it runs. The **Jobs** page lists the jobs the running app knows of, filtered by status, type and project, and a job's page shows its log, which you can search, copy and download. The list is not a history: a restart of the app forgets it.

## Registries and publishing

The **Registries** page lists the OCI registries you added, with **Test connection**, and **Edit** and **Remove** in each row's menu. **Add a registry** takes a name, an address such as `ghcr.io/nebari-dev` (start it with `http://` for a registry without TLS), and an optional username and password or token. The password or token is kept in this computer's keyring or, when `NEBI_SECRETS_KEY` is set (at least 32 characters), in a file in the data directory encrypted with that key; the key wins over the keyring. With neither, the page says passwords can't be saved: a registry can be added without one, and reads public repositories only. See [Registry Setup](/registry-setup/) for each registry's credentials.

**Publish** on a version lists your registries, each with the reference the version gets there; switch on the ones to publish to and **Save**. A published version shows **Published**, and where.

**Import from registry**, on the Registries page, picks a registry, a repository and a tag, and makes the bundle a new project with **Import** or **Import and install**. To try it, run a local registry with `docker run -d -p 5000:5000 registry:2`, add it with the address `http://localhost:5000/nebi`, publish a version to it, and import that version.

## Server

The **Server** page connects this machine to a [Nebi server](/server-setup/), once for the desktop app, `nebi-web` and the CLI. **Connect server** asks for the server's address, then signs you in in the browser with a code, or takes an API token from your identity provider. A server with `auth.type: dummy` takes a token only; `nebi server connect <url> --user <name>` is easier there.

![The Server page](/img/ui-server-page.png)

Connected, the page shows who you are signed in as and lists the server projects you have access to, with their latest version, owners and your role. **Import and install** makes a server project a project on this machine, linked to it, and the row's menu has **Import** (without installing), **Import another copy** once one exists, and **Manage access**. When the sign-in has expired or the server cannot be reached, a banner here says so, and actions on the server wait.

On a linked project's page:

- **Push to server** sends the version, and the ones before it that the server does not have, with the tag changes. The first push of a project asks for its name on the server and makes you its owner. A tag changed here and not pushed yet is dashed, and a version the server has shows **Push to server** while such a tag waits.
- **Pull** fetches the server's versions this machine does not have. Nothing is installed by a pull. The app also pulls in the background while it runs.
- When someone pushed first, the banner **New versions on the server** asks what to do with your unpushed versions: record them again on top of the server's (**Keep mine**), or drop them and take the server's (**Use the server's**). A tag that changed both here and on the server shows **Tags differ from the server**, with **Choose**.
- **Unlink from server** keeps the project and its versions on this machine and stops syncing it.

### Share a project

![The share dialog](/img/ui-share-dialog.png)

**Share** on a project page, and **Manage access** on the Server page, open the share dialog. Add people or groups with a role: **Owner** (push, manage access, delete the project), **Can edit** (push) or **Can view**. Each change can be undone from its notice. Only owners and server admins change access; others see who has it. A user or group appears in the search once they have signed in to the server. A project always keeps an owner, a user or a group.

## Help and theme

**Help** starts the tour of the page you are on (the project page has one, which also offers itself on your first visit), and **Docs** opens Nebi's GitHub repository. The theme menu sets light, dark or the system's theme. Both are remembered in the browser, separately for the desktop app and for each `nebi-web` address.

## The server UI

![The server UI](/img/ui-server-ui.png)

`nebi-server` serves its UI at every path outside `/api/v1` (under `server.base_path` when one is set). You sign in with the server's identity provider; on a server with `auth.type: dummy` the page asks for a username and, optionally, group names, and believes them. **Server projects** lists the projects you can see, with their latest version and owners, searchable and sortable. **Share** and **Manage access** open the same share dialog as the client UI, and owners and admins can **Delete from server…**, which asks for the project's name. To look inside a version, import the project in the client UI.
