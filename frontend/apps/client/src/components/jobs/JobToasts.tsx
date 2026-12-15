// The toasts of the watched jobs (src/store/watchedJobs.ts). Mounted once,
// in the frame, so a toast survives navigation. Each watched job polls
// GET /jobs/{id}; while it runs its toast is a loading toast with Cancel
// (POST /jobs/{id}/cancel); when it ends the toast says how, with View
// job, and the keys of src/lib/jobs.ts for its type are invalidated.

import { toast } from '@nebi/ui/components/ui/toast';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { useNavigate } from 'react-router-dom';
import type { Job } from '@/api/types';
import { useCancelJob, useJob } from '@/hooks/useJobs';
import { jobErrorText } from '@/lib/errors';
import { jobTypeLabel, keysToInvalidate, runningTitle } from '@/lib/jobs';
import { isActiveStatus } from '@/lib/polling';
import { type JobMessages, useWatchedJobs } from '@/store/watchedJobs';

export function JobToasts() {
  const jobs = useWatchedJobs((s) => s.jobs);
  return (
    <>
      {Object.values(jobs).map(({ job, messages }) => (
        <WatchedJobToast key={job.id} initial={job} messages={messages} />
      ))}
    </>
  );
}

function endToast(job: Job, messages: JobMessages | undefined) {
  const subject = job.project_name ? ` on ${job.project_name}` : '';
  switch (job.status) {
    case 'completed': {
      const custom = messages?.completed?.(job);
      return {
        type: 'success' as const,
        title: custom?.title ?? `${jobTypeLabel(job.type)} finished`,
        description:
          custom?.description ??
          (job.project_name ? `${job.project_name} is ready.` : undefined),
      };
    }
    case 'cancelled':
      return {
        type: 'default' as const,
        title: 'Job cancelled',
        description: `${jobTypeLabel(job.type)}${subject}. Nothing changed.`,
      };
    default:
      return {
        type: 'error' as const,
        title: messages?.failed ?? `${jobTypeLabel(job.type)} failed`,
        description: jobErrorText(job),
      };
  }
}

function WatchedJobToast({
  initial,
  messages,
}: {
  initial: Job;
  messages?: JobMessages;
}) {
  const id = initial.id as string;
  const { data } = useJob(id);
  const job = data ?? initial;
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const unwatch = useWatchedJobs((s) => s.unwatch);
  const cancel = useCancelJob();
  const toastId = useRef<string | null>(null);
  const navigateRef = useRef(navigate);
  navigateRef.current = navigate;
  const cancelRef = useRef(cancel.mutate);
  cancelRef.current = cancel.mutate;

  // The running toast, once.
  // biome-ignore lint/correctness/useExhaustiveDependencies: added once per watched job.
  useEffect(() => {
    if (toastId.current) return;
    toastId.current = toast.add({
      type: 'loading',
      title: messages?.running ?? runningTitle(job),
      description: job.stage ?? undefined,
      actionProps:
        job.type === 'delete_files'
          ? undefined
          : {
              children: 'Cancel',
              onClick: () => cancelRef.current(id),
            },
    });
  }, [id]);

  // The end.
  const ended = !isActiveStatus(job.status);
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs when the job ends.
  useEffect(() => {
    if (!ended || !toastId.current) return;
    for (const queryKey of keysToInvalidate(job)) {
      void queryClient.invalidateQueries({ queryKey });
    }
    const end = endToast(job, messages);
    toast.update(toastId.current, {
      ...end,
      actionProps: {
        children: 'View job',
        onClick: () => navigateRef.current(`/jobs/${id}`),
      },
    });
    unwatch(id);
  }, [ended]);

  // A running job's stage changes the toast's text.
  useEffect(() => {
    if (ended || !toastId.current || !job.stage) return;
    toast.update(toastId.current, { description: job.stage });
  }, [ended, job.stage]);

  return null;
}
