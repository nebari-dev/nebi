// The reads of the host bridge (src/lib/hostBridge.ts), built on the
// shared API module and key factory.

import { useQuery } from '@tanstack/react-query';
import { type JobList, jobsApi } from '@/api/jobs';
import { jobKeys } from '@/hooks/useJobs';
import { isActiveStatus, pollFasterWhile } from '@/lib/polling';

/**
 * GET /jobs, the most recent jobs first, polled as every list is
 * (assumption 38 of https://github.com/nebari-dev/nebi/issues/740): faster
 * while one of them runs. It shares its key with useJobs(), so a screen
 * that shows the same list reads it once. Off unless enabled.
 */
export function useJobListToWatch(enabled: boolean) {
  return useQuery({
    queryKey: jobKeys.list(),
    queryFn: ({ signal }) => jobsApi.list({}, signal),
    enabled,
    refetchInterval: pollFasterWhile<JobList>(
      (data) => data?.jobs?.some((j) => isActiveStatus(j.status)) ?? false,
    ),
  });
}
