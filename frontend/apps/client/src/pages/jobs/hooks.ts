// The Jobs pages' reads beyond the shared hooks, built on src/api and the
// shared key factories (the pattern is in src/hooks/useProjects.ts).

import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
} from '@tanstack/react-query';
import { useEffect, useMemo, useState } from 'react';
import { apiPath, apiUrl } from '@/api/http';
import type { JobList, JobListQuery } from '@/api/jobs';
import { jobsApi } from '@/api/jobs';
import type { Job } from '@/api/types';
import { versionsApi } from '@/api/versions';
import { jobKeys } from '@/hooks/useJobs';
import { useProjects } from '@/hooks/useProjects';
import { versionKeys } from '@/hooks/useVersions';
import { isActiveStatus, pollFasterWhile } from '@/lib/polling';

/** How many jobs a page of GET /jobs asks for. */
const JOBS_PAGE_SIZE = 50;

export type JobPagesQuery = Omit<JobListQuery, 'cursor' | 'limit'>;

/**
 * GET /jobs one page at a time (assumption 44 of
 * https://github.com/nebari-dev/nebi/issues/740): the next page is read
 * with the last page's next_cursor, and a refetch reads every loaded page
 * again in order. Polled, faster while a loaded job runs. The key is under
 * jobKeys.all, so a finished job and a cancel refresh it.
 */
export function useJobPages(query: JobPagesQuery) {
  return useInfiniteQuery({
    queryKey: [...jobKeys.all, 'pages', query] as const,
    queryFn: ({ pageParam, signal }) =>
      jobsApi.list(
        {
          ...query,
          limit: JOBS_PAGE_SIZE,
          ...(pageParam ? { cursor: pageParam } : {}),
        },
        signal,
      ),
    initialPageParam: '',
    getNextPageParam: (page: JobList) => page.next_cursor || undefined,
    placeholderData: keepPreviousData,
    refetchInterval: pollFasterWhile<{ pages: JobList[] }>(
      (data) =>
        data?.pages.some((page) =>
          page.jobs?.some((job) => isActiveStatus(job.status)),
        ) ?? false,
    ),
  });
}

/**
 * The IDs of the projects on this machine, from GET /projects, to tell a
 * job whose project is gone: a job keeps its project's name after the
 * delete. Undefined until the list is read.
 */
export function useProjectIds(): Set<string> | undefined {
  const projects = useProjects();
  return useMemo(
    () =>
      projects.data
        ? new Set((projects.data.projects ?? []).map((p) => p.id ?? ''))
        : undefined,
    [projects.data],
  );
}

/** Whether the project is gone from this machine; false until known. */
export function isGone(ids: Set<string> | undefined, projectId?: string) {
  return !!ids && !!projectId && !ids.has(projectId);
}

/**
 * The version a job recorded (create, create version, import), to name
 * it: “Added seaborn” (4a2e9f1). Nothing for a job with no version or
 * whose project is gone, and nothing until GET /projects says it is
 * here. A version never changes, so it is read once.
 */
export function useJobVersion(
  job: Pick<Job, 'project_id' | 'project_name' | 'version_id'>,
) {
  const projectId = job.project_id ?? '';
  const versionId = job.version_id ?? '';
  // Read only once the project is known to be here: a job keeps its
  // project's name after the delete, so the name no longer tells.
  const here = useProjectIds()?.has(projectId) ?? false;
  return useQuery({
    queryKey: versionKeys.detail(projectId, versionId),
    queryFn: ({ signal }) => versionsApi.get(projectId, versionId, signal),
    enabled: !!projectId && !!versionId && here,
    staleTime: Number.POSITIVE_INFINITY,
    retry: false,
  });
}

/** The URL of GET /jobs/{id}/logs, for a download link in the browser. */
export function jobLogUrl(id: string): string {
  return apiUrl(apiPath('/jobs/{id}/logs', { id }));
}

/** The time now, read again every second while running is true. */
export function useNow(running = true): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    if (!running) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [running]);
  return now;
}
