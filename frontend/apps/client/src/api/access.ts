// Who has access to a project on the server: by a local project linked to
// it (/projects/{id}/access) or by the server project
// (/server/projects/{id}/access), and searching the server's users and
// groups to share with. The roles are owner, edit and view.
import { apiPath, request } from './http';
import type { BodyOf, QueryOf, ResponseOf } from './types';

export type ServerAccess = ResponseOf<'/projects/{id}/access', 'get', 200>;
export type SetAccessRequest = BodyOf<
  '/projects/{id}/access/{kind}/{subject_id}',
  'put'
>;
export type AccessWrite = ResponseOf<
  '/projects/{id}/access/{kind}/{subject_id}',
  'put',
  200
>;
export type ServerUserList = ResponseOf<'/server/users', 'get', 200>;
export type ServerGroupList = ResponseOf<'/server/groups', 'get', 200>;
export type SubjectSearchQuery = QueryOf<'/server/users', 'get'>;

/** Whom a role goes to. */
export type SubjectKind = 'user' | 'group';

/** Which project the access is of: a local project or a server project. */
export type AccessTarget =
  | { local: string; server?: never }
  | { server: string; local?: never };

function accessPath(target: AccessTarget): string {
  return target.local !== undefined
    ? apiPath('/projects/{id}/access', { id: target.local })
    : apiPath('/server/projects/{id}/access', { id: target.server });
}

function subjectPath(
  target: AccessTarget,
  kind: SubjectKind,
  subjectId: string,
): string {
  const params = { kind, subject_id: subjectId };
  return target.local !== undefined
    ? apiPath('/projects/{id}/access/{kind}/{subject_id}', {
        id: target.local,
        ...params,
      })
    : apiPath('/server/projects/{id}/access/{kind}/{subject_id}', {
        id: target.server,
        ...params,
      });
}

export const accessApi = {
  /**
   * GET /projects/{id}/access or GET /server/projects/{id}/access: who has
   * which role on the project.
   */
  list: (target: AccessTarget, signal?: AbortSignal) =>
    request<ServerAccess>(accessPath(target), { signal }),

  /**
   * PUT /projects/{id}/access/{kind}/{subject_id} or
   * PUT /server/projects/{id}/access/{kind}/{subject_id}: gives a user or
   * a group a role. The answer holds the access after the write.
   */
  set: (
    target: AccessTarget,
    kind: SubjectKind,
    subjectId: string,
    body: SetAccessRequest,
  ) =>
    request<AccessWrite>(subjectPath(target, kind, subjectId), {
      method: 'PUT',
      body,
    }),

  /**
   * DELETE /projects/{id}/access/{kind}/{subject_id} or
   * DELETE /server/projects/{id}/access/{kind}/{subject_id}: removes a
   * user's or a group's access. The answer holds the access after the
   * write, or access null when the caller can no longer view the project.
   */
  remove: (target: AccessTarget, kind: SubjectKind, subjectId: string) =>
    request<AccessWrite>(subjectPath(target, kind, subjectId), {
      method: 'DELETE',
    }),

  /** GET /server/users: the server's users matching search. */
  searchUsers: (query: SubjectSearchQuery, signal?: AbortSignal) =>
    request<ServerUserList>('/server/users', { query, signal }),

  /** GET /server/groups: the server's groups matching search. */
  searchGroups: (query: SubjectSearchQuery, signal?: AbortSignal) =>
    request<ServerGroupList>('/server/groups', { query, signal }),
};
