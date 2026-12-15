// Jobs: list, read, cancel, and their output. Following a job's output
// live (SSE) is in src/hooks/useJobLog.ts, which uses logStreamUrl.
import { apiPath, apiUrl, request, requestText } from './http';
import type { QueryOf, ResponseOf } from './types';

export type JobList = ResponseOf<'/jobs', 'get', 200>;
export type JobListQuery = QueryOf<'/jobs', 'get'>;
export type JobResource = ResponseOf<'/jobs/{id}', 'get', 200>;

export const jobsApi = {
  /** GET /jobs: jobs, filtered and paged with next_cursor. */
  list: (query: JobListQuery = {}, signal?: AbortSignal) =>
    request<JobList>('/jobs', { query, signal }),

  /** GET /jobs/{id}: one job. */
  get: (id: string, signal?: AbortSignal) =>
    request<JobResource>(apiPath('/jobs/{id}', { id }), { signal }),

  /** POST /jobs/{id}/cancel: cancels a pending or running job. */
  cancel: (id: string) =>
    request<JobResource>(apiPath('/jobs/{id}/cancel', { id }), {
      method: 'POST',
    }),

  /** GET /jobs/{id}/logs: the job's output so far (its last 1 MiB), as text. */
  logs: (id: string, signal?: AbortSignal) =>
    requestText(apiPath('/jobs/{id}/logs', { id }), { signal }),

  /**
   * GET /jobs/{id}/logs/stream: the URL of the job's output as server-sent
   * events (log, skipped, done), for an EventSource.
   */
  logStreamUrl: (id: string) =>
    apiUrl(apiPath('/jobs/{id}/logs/stream', { id })),
};
