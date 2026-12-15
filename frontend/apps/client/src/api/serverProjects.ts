// The server's projects, as this machine's copy of the list holds them:
// list, refresh and one project.
import { apiPath, request } from './http';
import type { ResponseOf } from './types';

export type ServerProjectList = ResponseOf<'/server/projects', 'get', 200>;
export type ServerProject = ResponseOf<'/server/projects/{id}', 'get', 200>;

export const serverProjectsApi = {
  /** GET /server/projects: the copy of the server's list, searched by name. */
  list: (search?: string, signal?: AbortSignal) =>
    request<ServerProjectList>('/server/projects', {
      query: { search: search || undefined },
      signal,
    }),

  /** POST /server/projects/refresh: reads the list from the server again. */
  refresh: () =>
    request<ServerProjectList>('/server/projects/refresh', { method: 'POST' }),

  /** GET /server/projects/{id}: one server project, from the server. */
  get: (id: string, signal?: AbortSignal) =>
    request<ServerProject>(apiPath('/server/projects/{id}', { id }), {
      signal,
    }),
};
