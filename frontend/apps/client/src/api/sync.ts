// A local project against its server project: the sync state, refreshing
// it, push (and its check), pull, rebase and reset to the server's line.
import { apiPath, request } from './http';
import type { BodyOf, ResponseOf } from './types';

export type ProjectSync = ResponseOf<'/projects/{id}/sync', 'get', 200>;
export type PushRequest = BodyOf<'/projects/{id}/push', 'post'>;
export type PushCheck = ResponseOf<'/projects/{id}/push/check', 'post', 200>;
export type PullRequest = BodyOf<'/projects/{id}/pull', 'post'>;
export type ResetToServerRequest = BodyOf<
  '/projects/{id}/reset-to-server',
  'post'
>;
type JobResponse = ResponseOf<'/projects/{id}/push', 'post', 202>;

export const syncApi = {
  /** GET /projects/{id}/sync: where the project is against the server. */
  get: (id: string, signal?: AbortSignal) =>
    request<ProjectSync>(apiPath('/projects/{id}/sync', { id }), { signal }),

  /** POST /projects/{id}/sync/refresh: reads the server's line again. */
  refresh: (id: string) =>
    request<ProjectSync>(apiPath('/projects/{id}/sync/refresh', { id }), {
      method: 'POST',
    }),

  /** POST /projects/{id}/push/check: what a push would do, without pushing. */
  checkPush: (id: string, body: PushRequest) =>
    request<PushCheck>(apiPath('/projects/{id}/push/check', { id }), {
      method: 'POST',
      body,
    }),

  /** POST /projects/{id}/push: pushes the unpushed versions, in a job. */
  push: (id: string, body: PushRequest) =>
    request<JobResponse>(apiPath('/projects/{id}/push', { id }), {
      method: 'POST',
      body,
    }),

  /** POST /projects/{id}/pull: pulls the server's versions, in a job. */
  pull: (id: string, body: PullRequest = {}) =>
    request<JobResponse>(apiPath('/projects/{id}/pull', { id }), {
      method: 'POST',
      body,
    }),

  /** POST /projects/{id}/rebase: keeps my versions on top of the server's, in a job. */
  rebase: (id: string) =>
    request<JobResponse>(apiPath('/projects/{id}/rebase', { id }), {
      method: 'POST',
    }),

  /** POST /projects/{id}/reset-to-server: uses the server's versions, in a job. */
  resetToServer: (id: string, body: ResetToServerRequest = {}) =>
    request<JobResponse>(apiPath('/projects/{id}/reset-to-server', { id }), {
      method: 'POST',
      body,
    }),
};
