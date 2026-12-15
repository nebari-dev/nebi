---
title: "Registry Setup"
sidebar:
  order: 6
---

An OCI registry is a server that stores and distributes packages using the [Open Container Initiative](https://opencontainers.org/) standard. Nebi uses OCI registries to publish project bundles (a version's `pixi.toml` and `pixi.lock`) so anyone can import them without needing access to your Nebi server.

Nebi works with any OCI-compliant registry, for example:

- GitHub Container Registry (GHCR)
- Quay.io
- Docker Hub
- Amazon ECR
- Google Artifact Registry
- Azure Container Registry

## Configure a Registry

### GitHub Container Registry (GHCR)

GHCR is the easiest option if you already have a GitHub account. Go to GitHub Settings > Developer settings > Personal access tokens > **Tokens (classic)** and create a new token with the `write:packages` scope checked.

Then add the registry to Nebi:

```bash
nebi registry add \
  --name ghcr \
  --url ghcr.io \
  --namespace your-github-username-or-org \
  --username your-github-username
```

The `--namespace` is your username or organization on the registry. It becomes part of the URL: `ghcr.io/<namespace>/<repo-name>`. When prompted for a password, paste the token you created. To give it on stdin instead, as in a script, add `--password-stdin`.

:::tip
Public packages on GHCR are free. Anyone can import them with `nebi import ghcr.io/your-username/my-project:v1.0 --name my-project`.
:::

### Quay.io

Quay.io is a free container registry by Red Hat. To set it up:

1. Create a [public repository](https://docs.quay.io/guides/create-repo.html)
2. Create a [robot account](https://docs.quay.io/glossary/robot-accounts.html) (e.g., `nebi_push`)
3. In your repository settings, add the robot account with **Write** [permission](https://docs.quay.io/guides/repo-permissions.html)
4. Copy the robot account username and token

Then add the registry to Nebi:

```bash
nebi registry add \
  --name quay \
  --url quay.io \
  --namespace your-quay-username-or-org \
  --username "your-quay-username+nebi_push"
```

The username follows the format `username+robot_name`. When prompted for a password, paste the robot account token.

### Docker Hub

Docker Hub is the most widely used container registry. Create a [personal access token](https://docs.docker.com/security/access-tokens/) with **Read & Write** permission.

Then add the registry to Nebi:

```bash
nebi registry add \
  --name dockerhub \
  --url docker.io \
  --namespace your-dockerhub-username-or-org \
  --username your-dockerhub-username
```

Replace `your-dockerhub-username` with your Docker Hub username or organization. When prompted for a password, paste the access token.

## Check a Registry

`nebi registry list` lists the registries you added, `nebi registry check <name>` checks that one answers and accepts its credentials, and `nebi registry update` and `nebi registry remove` change and remove one. A registry on your own machine or network that speaks plain HTTP is added with an `http://` URL:

```bash
nebi registry add --name local --url http://localhost:5000 --namespace nebi
nebi registry check local
```

```text title="Output"
Added registry "local" at http://localhost:5000/nebi
Registry "local" at http://localhost:5000/nebi answered; it has no stored password, so no credentials were checked
```

## Import from a Public Registry

You do not need a Nebi server, an account, or registry credentials to consume a public environment. If someone publishes their project to a public OCI namespace, you can import it directly:

```bash
nebi import <registry>/<namespace>/<repo>:<tag> --name <project name>
```

For example:

```bash
nebi import ghcr.io/myorg/data-science:v1.0 --name data-science
```

This creates the project `data-science` in `~/nebi-projects/data-science`, with the bundle's `pixi.toml` and `pixi.lock` as its first version. Add `--install` to install the environment, ready to run with `pixi run` in that directory. A registry you added supplies its credentials when its host matches the reference; any other is read anonymously, over HTTPS.

:::note Imports do not overwrite existing files
`--path` sets the project directory. It may be an existing directory, but not one that already holds a `pixi.toml` or a `pixi.lock`, for example:

```bash
nebi import ghcr.io/myorg/data-science:v1.0 --name demo --path ./demo
```
:::

The bundle's `pixi.lock` must match its `pixi.toml` as the installed Pixi reads them: Nebi does not solve an imported bundle again, and refuses one whose lock is out of date.

`nebi registry browse <name>` lists the repositories of a registry you added, and `nebi registry browse <name> <repository>` the tags of one:

```bash
nebi registry browse local
nebi registry browse local nebi/my-data-project
```

```text title="Output"
REPOSITORY
nebi/my-data-project
TAG  DIGEST
v1   sha256:a44e7afffef3ec0d3551a2fe7fa8dbd050b2d0724d6aff95fb1c92196028ebc7
```

The client UI does the same on its Registries page: see [Registries and publishing](/ui/#registries-and-publishing).
