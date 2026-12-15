import { request } from './http';
import type { components, operations } from './schema.gen';

export type AccessList = components['schemas']['AccessList'];
export type Share = components['schemas']['Share'];
export type SubjectKind = components['schemas']['SubjectKind'];
export type AccessWriteResult = components['schemas']['AccessWriteResult'];
export type UserList = components['schemas']['UserList'];
export type GroupList = components['schemas']['GroupList'];
export type SubjectNotFoundDetails =
  components['schemas']['SubjectNotFoundDetails'];
type SearchQuery = NonNullable<
  operations['searchUsers']['parameters']['query']
>;

const accessPath = (projectId: string) =>
  `/projects/${encodeURIComponent(projectId)}/access`;
const sharePath = (projectId: string, kind: SubjectKind, subjectId: string) =>
  `${accessPath(projectId)}/${kind}/${encodeURIComponent(subjectId)}`;

/** Who has access to a project, and the people and groups to give it to. */
export const accessApi = {
  /** The project's shares, users first, then groups, and the caller's role. */
  list: (projectId: string, signal?: AbortSignal) =>
    request<AccessList>(accessPath(projectId), { signal }),

  /** Gives the user or the group the role, or changes the one it has. */
  set: (
    projectId: string,
    kind: SubjectKind,
    subjectId: string,
    role: components['schemas']['Role'],
  ) =>
    request<AccessWriteResult>(sharePath(projectId, kind, subjectId), {
      method: 'PUT',
      body: { role },
    }),

  /** Removes the share of the user or the group. */
  remove: (projectId: string, kind: SubjectKind, subjectId: string) =>
    request<void>(sharePath(projectId, kind, subjectId), {
      method: 'DELETE',
    }),

  /** A page of the users whose username holds the search. */
  searchUsers: (query: SearchQuery, signal?: AbortSignal) =>
    request<UserList>('/users', { query, signal }),

  /** A page of the groups whose name holds the search. */
  searchGroups: (query: SearchQuery, signal?: AbortSignal) =>
    request<GroupList>('/groups', { query, signal }),
};
