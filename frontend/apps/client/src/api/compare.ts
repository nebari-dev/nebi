// Comparing two versions of a project.
import { apiPath, request } from './http';
import type { QueryOf, ResponseOf } from './types';

export type VersionComparison = ResponseOf<
  '/projects/{id}/compare',
  'get',
  200
>;
export type CompareQuery = QueryOf<'/projects/{id}/compare', 'get'>;

export const compareApi = {
  /** GET /projects/{id}/compare: what changed from base to to, per platform. */
  compare: (id: string, query: CompareQuery, signal?: AbortSignal) =>
    request<VersionComparison>(apiPath('/projects/{id}/compare', { id }), {
      query,
      signal,
    }),
};
