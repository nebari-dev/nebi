// The one hook for a call that starts a job. It runs the call as a
// mutation, and when the answer carries a job, the window watches it: the
// job shows as a toast with Cancel while it runs (assumption 25 of
// https://github.com/nebari-dev/nebi/issues/740), and when it ends the
// toast reports the end, links to the job's page, and the keys of
// src/lib/jobs.ts JOB_INVALIDATIONS for its type are invalidated. The
// watching is done by <JobToasts> in the frame, so it survives navigation.
//
//   const install = useStartJob((body: InstallRequest) =>
//     projectsApi.install(project.id, body),
//   );
//   install.mutate({ version_id }, { onSuccess: ({ job }) => … });
//
// A screen that has better words for the toast passes messages.

import { useMutation } from '@tanstack/react-query';
import type { Job } from '@/api/types';
import { type JobMessages, useWatchedJobs } from '@/store/watchedJobs';

type WithJob = { job?: Job | null } | null | undefined;

export function useStartJob<TInput = void, TAnswer extends WithJob = WithJob>(
  start: (input: TInput) => Promise<TAnswer>,
  messages?: JobMessages,
) {
  const watch = useWatchedJobs((s) => s.watch);
  return useMutation({
    mutationFn: start,
    onSuccess: (answer) => {
      const job = answer?.job;
      if (job?.id) watch(job, messages);
    },
  });
}
