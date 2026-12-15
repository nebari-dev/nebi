// Jobs. The pattern is described in useProjects.ts. The jobs list is in
// src/pages/jobs/hooks.ts; watching a job a call started is useStartJob.ts;
// reading its output is useJobLog.ts.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { JobListQuery } from '@/api/jobs';
import { jobsApi } from '@/api/jobs';
import { isActiveStatus, POLL_INTERVALS } from '@/lib/polling';

export const jobKeys = {
  all: ['jobs'] as const,
  list: (query: JobListQuery = {}) => [...jobKeys.all, 'list', query] as const,
  detail: (id: string) => [...jobKeys.all, 'detail', id] as const,
  logs: (id: string) => [...jobKeys.all, 'logs', id] as const,
};

/** GET /jobs/{id}, polled fast while it runs and not at all once it ended. */
export function useJob(id: string | undefined) {
  return useQuery({
    queryKey: jobKeys.detail(id ?? ''),
    queryFn: ({ signal }) => jobsApi.get(id as string, signal),
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data && !isActiveStatus(query.state.data.status)
        ? false
        : POLL_INTERVALS.jobRunning,
  });
}

/** POST /jobs/{id}/cancel. */
export function useCancelJob() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => jobsApi.cancel(id),
    onSuccess: (job) => {
      if (job.id) queryClient.setQueryData(jobKeys.detail(job.id), job);
      return queryClient.invalidateQueries({ queryKey: jobKeys.all });
    },
  });
}
