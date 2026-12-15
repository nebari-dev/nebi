// Seeds a real nebi-server (auth.type dummy) over its HTTP API, as clients
// do: a first push (POST /projects) as the project's first owner, then
// shares (PUT /projects/{id}/access/{kind}/{subject_id}) given by that
// owner. A version's ID and content hash are computed here exactly as
// internal/artifact.VersionID and internal/contenthash.Hash compute them,
// so the server accepts the push. No Go program is needed.
import { createHash } from 'node:crypto';
import { type APIRequestContext, expect } from '@playwright/test';

type Role = 'owner' | 'edit' | 'view';

export interface SeedShare {
  kind: 'user' | 'group';
  /** A username or a group name. */
  name: string;
  role: Role;
}

export interface SeedProject {
  /** Follows the project name rule: lowercase letters, digits, `.`, `_`, `-`. */
  name: string;
  /** The first owner, who pushes the first version. */
  owner: string;
  description?: string;
  /** More shares, given by the owner after the push. */
  shares?: SeedShare[];
  /** How many versions the line has (the others are pushed on the first). */
  versions?: number;
}

/** The unsigned token of a dummy server, as api.DummyToken makes it. */
export function dummyToken(user: string, groups: string[] = []): string {
  const part = (value: object) =>
    Buffer.from(JSON.stringify(value)).toString('base64url');
  const claims = groups.length > 0 ? { user, groups } : { user };
  return `${part({ alg: 'none', typ: 'JWT' })}.${part(claims)}.`;
}

/** artifact.VersionID: SHA-256 of the length-prefixed fields, in hex. */
function versionId(
  base: string,
  manifest: string,
  lock: string,
  author: string,
  createdAtMicros: bigint,
): string {
  const hash = createHash('sha256');
  for (const field of [base, manifest, lock, author, createdAtMicros.toString()]) {
    hash.update(`${Buffer.byteLength(field)}:`);
    hash.update(field);
  }
  return hash.digest('hex');
}

/** contenthash.Hash: "sha-" and 12 hex characters of SHA-256(toml, sep, lock). */
function contentHash(manifest: string, lock: string): string {
  const hash = createHash('sha256');
  hash.update(manifest);
  hash.update('\n---\n');
  hash.update(lock);
  return `sha-${hash.digest('hex').slice(0, 12)}`;
}

function manifestFor(name: string, i: number): string {
  return `[workspace]\nname = ${JSON.stringify(name)}\nchannels = ["conda-forge"]\nplatforms = ["linux-64"]\n\n[dependencies]\npython = "3.${10 + i}.*"\n`;
}

function lockFor(i: number): string {
  return `version: 6\nenvironments: {}\npackages: []\n# ${i}\n`;
}

let clock = 0;

/** A version body for POST /projects or POST /projects/{id}/versions. */
function versionBody(
  name: string,
  i: number,
  author: string,
  description: string,
  base?: string,
) {
  // A creation time in the past, a millisecond apart from the last one.
  const ms = Date.now() - 60_000 + (clock++ % 50_000);
  const createdAt = new Date(ms);
  const manifest = manifestFor(name, i);
  const lock = lockFor(i);
  return {
    id: versionId(base ?? '', manifest, lock, author, BigInt(ms) * 1000n),
    ...(base ? { base_version_id: base } : {}),
    content_hash: contentHash(manifest, lock),
    author,
    description,
    created_at: createdAt.toISOString(),
    manifest,
    lock,
  };
}

/** A client for the API of the server at baseURL (the app's URL). */
export class Seeder {
  private readonly api: string;

  constructor(
    private readonly request: APIRequestContext,
    baseURL: string,
  ) {
    this.api = `${baseURL.replace(/\/$/, '')}/api/v1`;
  }

  private headers(user: string, groups: string[] = []) {
    return { Authorization: `Bearer ${dummyToken(user, groups)}` };
  }

  /**
   * Makes the user exist on the server, a member of the groups (which then
   * exist too): their first request does that, as a sign-in would.
   */
  async signIn(user: string, groups: string[] = []): Promise<string> {
    const me = await this.request.get(`${this.api}/auth/me`, {
      headers: this.headers(user, groups),
    });
    expect(me.status(), await me.text()).toBe(200);
    return (await me.json()).id;
  }

  private async subjectId(as: string, share: SeedShare): Promise<string> {
    if (share.kind === 'user') return this.signIn(share.name);
    const list = await this.request.get(`${this.api}/groups`, {
      headers: this.headers(as),
      params: { search: share.name },
    });
    expect(list.status(), await list.text()).toBe(200);
    const found = (await list.json()).groups.find(
      (g: { name: string }) => g.name === share.name,
    );
    if (found) return found.id;
    // A group exists once a token has listed it.
    await this.signIn(`${share.name}-member`, [share.name]);
    return this.subjectId(as, share);
  }

  /** Creates the project and gives its shares; returns its ID. */
  async project(project: SeedProject): Promise<string> {
    await this.signIn(project.owner);
    const description = project.description ?? `Created ${project.name}`;
    const first = versionBody(project.name, 0, project.owner, description);
    const created = await this.request.post(`${this.api}/projects`, {
      headers: this.headers(project.owner),
      data: { name: project.name, version: first },
    });
    expect(created.status(), await created.text()).toBe(201);
    const { id } = await created.json();
    let base = first.id;
    for (let i = 1; i < (project.versions ?? 1); i++) {
      const next = versionBody(
        project.name,
        i,
        project.owner,
        i === (project.versions ?? 1) - 1 ? description : `Step ${i}`,
        base,
      );
      const pushed = await this.request.post(
        `${this.api}/projects/${id}/versions`,
        { headers: this.headers(project.owner), data: next },
      );
      expect(pushed.status(), await pushed.text()).toBe(201);
      base = next.id;
    }
    for (const share of project.shares ?? []) {
      const subject = await this.subjectId(project.owner, share);
      const given = await this.request.put(
        `${this.api}/projects/${id}/access/${share.kind}/${subject}`,
        { headers: this.headers(project.owner), data: { role: share.role } },
      );
      expect(given.status(), await given.text()).toBe(200);
    }
    return id;
  }

  /** The ID of the project with the name, as the user sees it. */
  async projectId(user: string, name: string): Promise<string> {
    const list = await this.request.get(`${this.api}/projects`, {
      headers: this.headers(user),
      params: { limit: 500 },
    });
    expect(list.status(), await list.text()).toBe(200);
    const found = (await list.json()).projects.find(
      (p: { name: string }) => p.name === name,
    );
    expect(found, `${user} sees ${name}`).toBeTruthy();
    return found.id;
  }

  /** The ID of the group, which a token has to have listed. */
  async groupId(name: string): Promise<string> {
    return this.subjectId(`${name}-member`, {
      kind: 'group',
      name,
      role: 'view',
    });
  }

  /** The project's shares as the user reads them: "kind:name=role", in order. */
  async accessAs(user: string, id: string, groups: string[] = []) {
    const answer = await this.request.get(`${this.api}/projects/${id}/access`, {
      headers: this.headers(user, groups),
    });
    expect(answer.status(), await answer.text()).toBe(200);
    const list = await answer.json();
    return list.shares.map(
      (s: { subject: { kind: string; name: string }; role: string }) =>
        `${s.subject.kind}:${s.subject.name}=${s.role}`,
    ) as string[];
  }

  /**
   * PUT, or DELETE when role is null, /projects/{id}/access/{kind}/{subject}
   * as the user; returns the answer's status and code.
   */
  async setAccessAs(
    user: string,
    groups: string[],
    id: string,
    kind: 'user' | 'group',
    subjectId: string,
    role: Role | null,
  ) {
    const url = `${this.api}/projects/${id}/access/${kind}/${subjectId}`;
    const headers = this.headers(user, groups);
    const answer = role
      ? await this.request.put(url, { headers, data: { role } })
      : await this.request.delete(url, { headers });
    const body = answer.status() === 204 ? null : await answer.json();
    return { status: answer.status(), code: body?.error?.code as string };
  }

  /** DELETE /projects/{id} as the user; returns the answer's status and code. */
  async deleteAs(user: string, id: string, groups: string[] = []) {
    const answer = await this.request.delete(`${this.api}/projects/${id}`, {
      headers: this.headers(user, groups),
    });
    const body = answer.status() === 204 ? null : await answer.json();
    return { status: answer.status(), code: body?.error?.code as string };
  }
}

/** A prefix no earlier run on the same server used. */
export function runId(): string {
  return Date.now().toString(36);
}
