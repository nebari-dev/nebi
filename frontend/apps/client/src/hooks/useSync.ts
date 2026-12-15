// A project's sync with the server. The pattern is described in
// useProjects.ts. Push, pull, rebase and reset are in
// src/features/sync/hooks.ts; the jobs they start are invalidated by the
// table in src/lib/jobs.ts.

import { useQuery } from '@tanstack/react-query';
import { syncApi } from '@/api/sync';
import { pollEvery } from '@/lib/polling';

export const syncKeys = {
  all: ['sync'] as const,
  project: (projectId: string) => [...syncKeys.all, projectId] as const,
};

/** GET /projects/{id}/sync. */
export function useProjectSync(projectId: string, enabled = true) {
  return useQuery({
    queryKey: syncKeys.project(projectId),
    queryFn: ({ signal }) => syncApi.get(projectId, signal),
    refetchInterval: pollEvery('idle'),
    enabled,
  });
}
