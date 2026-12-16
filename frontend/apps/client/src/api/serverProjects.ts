// The server's projects, as this machine's copy of the list holds them:
// list, refresh and one project.
import { apiPath, request } from './http';
import type { QueryOf, ResponseOf } from './types';

export type ServerProjectList = ResponseOf<'/server/projects', 'get', 200>;
export type ServerProjectListQuery = QueryOf<'/server/projects', 'get'>;
export type ServerProjectSort = NonNullable<ServerProjectListQuery['sort']>;
export type ServerProject = ResponseOf<'/server/projects/{id}', 'get', 200>;

export const serverProjectsApi = {
  /**
   * GET /server/projects: a page of the copy of the server's list,
   * searched by name, sorted, and paged with next_cursor.
   */
  list: (query: ServerProjectListQuery = {}, signal?: AbortSignal) =>
    request<ServerProjectList>('/server/projects', {
      query: { ...query, search: query.search || undefined },
      signal,
    }),

  /**
   * POST /server/projects/refresh: reads the list from the server again,
   * and answers the first page of the copy.
   */
  refresh: () =>
    request<ServerProjectList>('/server/projects/refresh', { method: 'POST' }),

  /** GET /server/projects/{id}: one server project, from the server. */
  get: (id: string, signal?: AbortSignal) =>
    request<ServerProject>(apiPath('/server/projects/{id}', { id }), {
      signal,
    }),
};
