// Comparing two versions. The pattern is described in useProjects.ts.

import { useQuery } from '@tanstack/react-query';
import type { CompareQuery } from '@/api/compare';
import { compareApi } from '@/api/compare';
import { versionKeys } from './useVersions';

export const compareKeys = {
  compare: (projectId: string, query: CompareQuery) =>
    [...versionKeys.project(projectId), 'compare', query] as const,
};

/** GET /projects/{id}/compare. */
export function useCompare(projectId: string, query: CompareQuery) {
  return useQuery({
    queryKey: compareKeys.compare(projectId, query),
    queryFn: ({ signal }) => compareApi.compare(projectId, query, signal),
    enabled: !!query.base && !!query.to,
  });
}
