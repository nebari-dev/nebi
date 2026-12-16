// A stand-in for nebi-server's API on MSW: GET /auth/config, GET /auth/me
// answering for a dummy token or an access token of the fake provider, the
// projects (GET /projects in pages, DELETE /projects/{id}) and their access
// (GET, PUT and DELETE /projects/{id}/access..., GET /users and GET
// /groups) with the rules of the real server: a caller sees the projects
// shared with them or their groups, an admin sees all of them as an owner,
// only an owner or an admin may delete or change access, anyone who can
// view may remove their own share, and the last owner stays.
import { HttpResponse, http } from 'msw';
import type { AuthConfig, CurrentUser } from '@/api/auth';
import type { Project, Role, Subject, VersionRef } from '@/api/projects';
import { CLIENT_ID, type FakeProvider, ISSUER } from './fakeProvider';

const refusal = (status: number, code: string, message: string) =>
  HttpResponse.json({ error: { code, message, details: {} } }, { status });

const unauthorized = () =>
  HttpResponse.json(
    {
      error: {
        code: 'unauthorized',
        message:
          'the token is missing, expired or not from the server’s identity provider',
        details: {},
      },
    },
    { status: 401 },
  );

function claims(token: string): Record<string, unknown> | null {
  const parts = token.split('.');
  if (parts.length !== 3) return null;
  try {
    return JSON.parse(atob(parts[1].replace(/-/g, '+').replace(/_/g, '/')));
  } catch {
    return null;
  }
}

interface FakeServerOptions {
  /** The base path the API is served under. */
  basePath?: string;
  /** dummy, or oidc with the fake provider. */
  provider?: FakeProvider;
  /** The groups that make a user an admin. */
  adminGroups?: string[];
  /** Whether GET /auth/config fails as a network error does. */
  unreachable?: boolean;
  /** The most projects a page of GET /projects holds, below its limit. */
  pageSize?: number;
}

/** A share of a fake project: a role given to a user or a group, by name. */
export interface FakeShare {
  kind: 'user' | 'group';
  name: string;
  role: Role;
}

/** A project of the fake server, as a test describes it. */
interface FakeProjectInput {
  name: string;
  shares: FakeShare[];
  /** The latest version's description; left out for none. */
  description?: string;
  /** Who pushed the latest version. */
  pushedBy?: string;
  /** When the latest version was pushed. */
  pushedAt?: Date | string;
  versionCount?: number;
}

interface FakeProject extends FakeProjectInput {
  id: string;
  versionId: string;
}

const ROLE_RANK: Record<Role, number> = { view: 1, edit: 2, owner: 3 };

/** A UUID from a counter, so every test makes the same IDs. */
function uuid(prefix: string, n: number): string {
  return `${prefix}-0000-4000-8000-${String(n).padStart(12, '0')}`;
}

/** A 64-character hex version ID from a counter. */
function versionId(n: number): string {
  return `${n.toString(16).padStart(7, '0')}${'ab'.repeat(28)}6`.slice(0, 64);
}

export class FakeServer {
  readonly options: FakeServerOptions;
  /** The Authorization header of every request to /auth/me. */
  readonly meRequests: (string | null)[] = [];
  /** Every request to GET /projects: its limit and cursor. */
  readonly listRequests: { limit: string | null; cursor: string | null }[] = [];
  /** The ID of every project a DELETE removed. */
  readonly deleted: string[] = [];
  /** Every access write: "PUT kind:name role" or "DELETE kind:name". */
  readonly accessWrites: string[] = [];
  /** The `search` of every request to GET /users and GET /groups. */
  readonly searches: string[] = [];
  private projects: FakeProject[] = [];
  private userIds = new Map<string, string>();
  private groupIds = new Map<string, string>();
  // The users and the groups the search endpoints find: those that signed
  // in or that a token listed, and those a share names.
  private seenUsers = new Set<string>();
  private seenGroups = new Set<string>();

  constructor(options: FakeServerOptions = {}) {
    this.options = { adminGroups: ['admin'], ...options };
    // The user the fake provider signs in.
    this.userIds.set('priya.shah', '00000000-0000-4000-8000-000000000001');
  }

  /** The ID of the user with the username. */
  userId(username: string): string {
    let id = this.userIds.get(username);
    if (!id) {
      id = uuid('00000000', this.userIds.size + 2);
      this.userIds.set(username, id);
    }
    return id;
  }

  private groupId(name: string): string {
    let id = this.groupIds.get(name);
    if (!id) {
      id = uuid('11111111', this.groupIds.size + 1);
      this.groupIds.set(name, id);
    }
    return id;
  }

  /** Adds a project; returns its ID. */
  addProject(input: FakeProjectInput): string {
    const n = this.projects.length + 1;
    const project: FakeProject = {
      ...input,
      shares: [...input.shares],
      id: uuid('22222222', n),
      versionId: versionId(n),
    };
    for (const share of input.shares) {
      if (share.kind === 'user') this.addUser(share.name);
      else this.addGroup(share.name);
    }
    this.projects.push(project);
    return project.id;
  }

  /** Removes the project with the name, as a delete by someone else does. */
  removeProject(name: string): void {
    this.projects = this.projects.filter((p) => p.name !== name);
  }

  /** The names of the projects the server holds. */
  get projectNames(): string[] {
    return this.projects.map((p) => p.name);
  }

  /** Makes the user exist, as their first sign-in does; returns their ID. */
  addUser(username: string): string {
    this.seenUsers.add(username);
    return this.userId(username);
  }

  /** Makes the group exist, as a token that lists it does; returns its ID. */
  addGroup(name: string): string {
    this.seenGroups.add(name);
    return this.groupId(name);
  }

  /** The shares of the project with the name, as kind:name=role, in order. */
  sharesOf(name: string): string[] {
    const project = this.projects.find((p) => p.name === name);
    return (project?.shares ?? []).map((s) => `${s.kind}:${s.name}=${s.role}`);
  }

  /** Sets a share of a project, as a change by someone else does. */
  setShare(projectName: string, share: FakeShare): void {
    const project = this.projects.find((p) => p.name === projectName);
    if (!project) throw new Error(`no project ${projectName}`);
    project.shares = project.shares.filter(
      (s) => !(s.kind === share.kind && s.name === share.name),
    );
    project.shares.push(share);
  }

  /** Removes a share of a project, as a change by someone else does. */
  removeShare(projectName: string, kind: FakeShare['kind'], name: string) {
    const project = this.projects.find((p) => p.name === projectName);
    if (!project) throw new Error(`no project ${projectName}`);
    project.shares = project.shares.filter(
      (s) => !(s.kind === kind && s.name === name),
    );
  }

  private subjectOf(kind: string): FakeShare['kind'] | null {
    return kind === 'user' || kind === 'group' ? kind : null;
  }

  /** The name of the user or the group with the ID, or null. */
  private nameOf(kind: 'user' | 'group', id: string): string | null {
    const ids = kind === 'user' ? this.userIds : this.groupIds;
    for (const [name, known] of ids) {
      if (known === id) return name;
    }
    return null;
  }

  /**
   * The access list after a write, as the caller reads it: undefined when
   * they can no longer view the project.
   */
  private accessAfter(
    id: string,
    who: { user: { username: string; admin: boolean }; groups: string[] },
  ) {
    const project = this.projects.find((p) => p.id === id);
    if (!project) return undefined;
    const role = this.roleOf(
      project,
      who.user.username,
      who.groups,
      who.user.admin,
    );
    return role ? this.accessList(project, role) : undefined;
  }

  /** The shares as GET /projects/{id}/access lists them. */
  private accessList(project: FakeProject, role: Role) {
    const shares = [...project.shares]
      .sort((a, b) =>
        a.kind !== b.kind
          ? a.kind === 'user'
            ? -1
            : 1
          : a.name.localeCompare(b.name),
      )
      .map((s) => ({
        subject: {
          kind: s.kind,
          id: s.kind === 'user' ? this.userId(s.name) : this.groupId(s.name),
          name: s.name,
        },
        role: s.role,
        given_by: { id: this.userId('someone'), username: 'someone' },
        given_at: new Date(0).toISOString(),
      }));
    return { role, shares };
  }

  /** What the search endpoints find: names the server has seen. */
  private search(names: Iterable<string>, url: URL) {
    const needle = (url.searchParams.get('search') ?? '').toLowerCase();
    const limit = Number(url.searchParams.get('limit') ?? 100);
    return [...names]
      .filter((name) => name.toLowerCase().includes(needle))
      .sort((a, b) => a.localeCompare(b))
      .slice(0, limit);
  }

  private roleOf(
    project: FakeProject,
    username: string,
    groups: string[],
    admin: boolean,
  ): Role | null {
    if (admin) return 'owner';
    let best: Role | null = null;
    for (const share of project.shares) {
      const mine =
        share.kind === 'user'
          ? share.name === username
          : groups.includes(share.name);
      if (mine && (!best || ROLE_RANK[share.role] > ROLE_RANK[best])) {
        best = share.role;
      }
    }
    return best;
  }

  private toProject(project: FakeProject, role: Role): Project {
    const owners: Subject[] = project.shares
      .filter((s) => s.role === 'owner')
      .map((s) => ({
        kind: s.kind,
        id: s.kind === 'user' ? this.userId(s.name) : this.groupId(s.name),
        name: s.name,
      }))
      .sort((a, b) =>
        a.kind !== b.kind
          ? a.kind === 'user'
            ? -1
            : 1
          : a.name.localeCompare(b.name),
      );
    const pusher =
      project.pushedBy ??
      project.shares.find((s) => s.kind === 'user')?.name ??
      'someone';
    const pushedAt = new Date(project.pushedAt ?? Date.now() - 3_600_000);
    const latest: VersionRef = {
      id: project.versionId,
      pushed_by: { id: this.userId(pusher), username: pusher },
      pushed_at: pushedAt.toISOString(),
    };
    if (project.description !== undefined) {
      latest.description = project.description;
    }
    return {
      id: project.id,
      name: project.name,
      owners,
      role,
      latest_version: latest,
      version_count: project.versionCount ?? 1,
      created_at: pushedAt.toISOString(),
    };
  }

  /** The caller of a request, with their groups, or null. */
  private who(authorization: string | null) {
    const user = this.caller(authorization);
    if (!user) return null;
    const found = this.options.provider
      ? null
      : claims(authorization?.replace(/^Bearer /, '') ?? '');
    const groups = Array.isArray(found?.groups)
      ? (found.groups as string[])
      : [];
    return { user, groups };
  }

  get config(): AuthConfig {
    return this.options.provider
      ? {
          type: 'oidc',
          issuer_url: ISSUER,
          client_id: CLIENT_ID,
          scopes: ['openid', 'profile', 'email'],
        }
      : { type: 'dummy' };
  }

  private caller(authorization: string | null): CurrentUser | null {
    const token = authorization?.startsWith('Bearer ')
      ? authorization.slice('Bearer '.length)
      : '';
    if (this.options.provider) {
      if (!this.options.provider.valid.has(token)) return null;
      return {
        id: '00000000-0000-4000-8000-000000000001',
        username: 'priya.shah',
        email: 'priya@example.com',
        avatar_url: '',
        admin: false,
      };
    }
    const found = claims(token);
    if (!found || typeof found.user !== 'string') return null;
    const groups = Array.isArray(found.groups)
      ? (found.groups as string[])
      : [];
    this.seenUsers.add(found.user);
    for (const group of groups) this.addGroup(group);
    return {
      id: this.userId(found.user),
      username: found.user,
      email: '',
      avatar_url: '',
      admin: groups.some((g) => this.options.adminGroups?.includes(g)),
    };
  }

  handlers() {
    const api = `${window.location.origin}${this.options.basePath ?? ''}/api/v1`;
    return [
      http.get(`${api}/auth/config`, () =>
        this.options.unreachable
          ? HttpResponse.error()
          : HttpResponse.json(this.config),
      ),
      http.get(`${api}/auth/me`, ({ request }) => {
        const authorization = request.headers.get('Authorization');
        this.meRequests.push(authorization);
        const user = this.caller(authorization);
        return user ? HttpResponse.json(user) : unauthorized();
      }),
      http.get(`${api}/projects`, ({ request }) => {
        const who = this.who(request.headers.get('Authorization'));
        if (!who) return unauthorized();
        const url = new URL(request.url);
        const limitParam = url.searchParams.get('limit');
        const cursor = url.searchParams.get('cursor');
        this.listRequests.push({ limit: limitParam, cursor });
        const limit = limitParam === null ? 100 : Number(limitParam);
        if (!Number.isInteger(limit) || limit < 1 || limit > 500) {
          return refusal(422, 'invalid_parameter', 'limit is out of range');
        }
        const start = cursor === null ? 0 : Number(cursor);
        if (!Number.isInteger(start) || start < 0) {
          return refusal(422, 'invalid_parameter', 'cursor is not valid');
        }
        const visible = this.projects
          .map((p) => ({
            p,
            role: this.roleOf(p, who.user.username, who.groups, who.user.admin),
          }))
          .filter((entry): entry is { p: FakeProject; role: Role } =>
            Boolean(entry.role),
          )
          .sort((a, b) => (a.p.name < b.p.name ? -1 : 1));
        const size = Math.min(limit, this.options.pageSize ?? limit);
        const page = visible.slice(start, start + size);
        const next = start + size < visible.length ? String(start + size) : '';
        return HttpResponse.json({
          projects: page.map(({ p, role }) => this.toProject(p, role)),
          next_cursor: next,
        });
      }),
      http.delete(`${api}/projects/:id`, ({ request, params }) => {
        const who = this.who(request.headers.get('Authorization'));
        if (!who) return unauthorized();
        const project = this.projects.find((p) => p.id === params.id);
        if (!project) {
          return refusal(404, 'not_found', 'no project has that ID');
        }
        const role = this.roleOf(
          project,
          who.user.username,
          who.groups,
          who.user.admin,
        );
        if (role !== 'owner') {
          return refusal(403, 'forbidden', 'the caller is not an owner');
        }
        this.projects = this.projects.filter((p) => p !== project);
        this.deleted.push(project.id);
        return new HttpResponse(null, { status: 204 });
      }),
      http.get(`${api}/projects/:id/access`, ({ request, params }) => {
        const who = this.who(request.headers.get('Authorization'));
        if (!who) return unauthorized();
        const project = this.projects.find((p) => p.id === params.id);
        if (!project) {
          return refusal(404, 'not_found', 'no project has that ID');
        }
        const role = this.roleOf(
          project,
          who.user.username,
          who.groups,
          who.user.admin,
        );
        if (!role) {
          return refusal(403, 'forbidden', 'the caller cannot view it');
        }
        return HttpResponse.json(this.accessList(project, role));
      }),
      http.put(
        `${api}/projects/:id/access/:kind/:subject`,
        async ({ request, params }) => {
          const who = this.who(request.headers.get('Authorization'));
          if (!who) return unauthorized();
          const project = this.projects.find((p) => p.id === params.id);
          if (!project) {
            return refusal(404, 'not_found', 'no project has that ID');
          }
          const kind = this.subjectOf(String(params.kind));
          if (!kind) {
            return refusal(422, 'invalid_parameter', 'kind is not valid');
          }
          const role = this.roleOf(
            project,
            who.user.username,
            who.groups,
            who.user.admin,
          );
          if (role !== 'owner') {
            return refusal(403, 'forbidden', 'the caller is not an owner');
          }
          const body = (await request.json()) as { role?: Role };
          if (!body.role || !(body.role in ROLE_RANK)) {
            return refusal(400, 'invalid_body', 'role is not valid');
          }
          const name = this.nameOf(kind, String(params.subject));
          if (!name) {
            return HttpResponse.json(
              {
                error: {
                  code: 'not_found',
                  message: 'the server has no such subject',
                  details: {
                    subject_kind: kind,
                    subject_id: String(params.subject),
                  },
                },
              },
              { status: 404 },
            );
          }
          const before = project.shares.find(
            (s) => s.kind === kind && s.name === name,
          );
          const owners = project.shares.filter((s) => s.role === 'owner');
          if (
            before?.role === 'owner' &&
            body.role !== 'owner' &&
            owners.length === 1
          ) {
            return refusal(409, 'last_owner', 'the last owner');
          }
          this.accessWrites.push(`PUT ${kind}:${name} ${body.role}`);
          this.setShare(project.name, { kind, name, role: body.role });
          // The answer holds the access list after the write.
          return HttpResponse.json({
            share: {
              subject: { kind, id: String(params.subject), name },
              role: body.role,
              given_by: { id: who.user.id, username: who.user.username },
              given_at: new Date().toISOString(),
            },
            changed: before?.role !== body.role,
            ...(before ? { previous_role: before.role } : {}),
            access: this.accessAfter(project.id, who),
          });
        },
      ),
      http.delete(
        `${api}/projects/:id/access/:kind/:subject`,
        ({ request, params }) => {
          const who = this.who(request.headers.get('Authorization'));
          if (!who) return unauthorized();
          const project = this.projects.find((p) => p.id === params.id);
          if (!project) {
            return refusal(404, 'not_found', 'no project has that ID');
          }
          const kind = this.subjectOf(String(params.kind));
          if (!kind) {
            return refusal(422, 'invalid_parameter', 'kind is not valid');
          }
          const role = this.roleOf(
            project,
            who.user.username,
            who.groups,
            who.user.admin,
          );
          const own = kind === 'user' && params.subject === who.user.id;
          if (!role || (role !== 'owner' && !own)) {
            return refusal(403, 'forbidden', 'the caller is not an owner');
          }
          const name = this.nameOf(kind, String(params.subject));
          const before = project.shares.find(
            (s) => s.kind === kind && s.name === name,
          );
          if (!name || !before) {
            return HttpResponse.json({
              changed: false,
              access: this.accessAfter(project.id, who),
            });
          }
          const owners = project.shares.filter((s) => s.role === 'owner');
          if (before.role === 'owner' && owners.length === 1) {
            return refusal(409, 'last_owner', 'the last owner');
          }
          this.accessWrites.push(`DELETE ${kind}:${name}`);
          this.removeShare(project.name, kind, name);
          // The answer holds the access list after the write, left out
          // when the caller can no longer view the project.
          return HttpResponse.json({
            changed: true,
            previous_role: before.role,
            access: this.accessAfter(project.id, who),
          });
        },
      ),
      http.get(`${api}/users`, ({ request }) => {
        const who = this.who(request.headers.get('Authorization'));
        if (!who) return unauthorized();
        const url = new URL(request.url);
        this.searches.push(`users:${url.searchParams.get('search') ?? ''}`);
        return HttpResponse.json({
          users: this.search(this.seenUsers, url).map((username) => ({
            id: this.userId(username),
            username,
          })),
          next_cursor: '',
        });
      }),
      http.get(`${api}/groups`, ({ request }) => {
        const who = this.who(request.headers.get('Authorization'));
        if (!who) return unauthorized();
        const url = new URL(request.url);
        this.searches.push(`groups:${url.searchParams.get('search') ?? ''}`);
        return HttpResponse.json({
          groups: this.search(this.seenGroups, url).map((name) => ({
            id: this.groupId(name),
            name,
          })),
          next_cursor: '',
        });
      }),
      ...(this.options.provider?.handlers() ?? []),
    ];
  }
}

/** The claims of the dummy token of a request to /auth/me. */
export function dummyClaims(authorization: string | null) {
  return claims(authorization?.replace(/^Bearer /, '') ?? '');
}
