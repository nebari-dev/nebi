// The reads of the host bridge (src/lib/hostBridge.ts), built on the
// shared API module and key factory.

import { type QueryKey, useQuery, useQueryClient } from '@tanstack/react-query';
import { jobsApi } from '@/api/jobs';
import type { Job } from '@/api/types';
import { jobKeys } from '@/hooks/useJobs';
import { readJobsSince } from '@/lib/hostBridge';
import { isActiveStatus, pollFasterWhile } from '@/lib/polling';

/**
 * The key of the bridge's job list. It is under jobKeys.all, so whatever
 * makes the job lists stale makes it stale too.
 */
export const hostBridgeJobsKey: QueryKey = [...jobKeys.all, 'host-bridge'];

/**
 * GET /jobs, the most recent jobs first, polled as every list is
 * (assumption 38 of https://github.com/nebari-dev/nebi/issues/740): faster
 * while one of them runs. Each read goes on past the first page while it
 * has not reached the jobs the read before needs followed (readJobsSince),
 * so a completion is seen however many jobs were created meanwhile. Off
 * unless enabled.
 */
export function useJobListToWatch(enabled: boolean) {
  const queryClient = useQueryClient();
  return useQuery({
    queryKey: hostBridgeJobsKey,
    queryFn: ({ signal }) =>
      readJobsSince(
        queryClient.getQueryData<Job[]>(hostBridgeJobsKey),
        (cursor) => jobsApi.list(cursor ? { cursor } : {}, signal),
      ),
    enabled,
    refetchInterval: pollFasterWhile<Job[]>(
      (jobs) => jobs?.some((j) => isActiveStatus(j.status)) ?? false,
    ),
  });
}
