// The toasts of the watched jobs (src/store/watchedJobs.ts), as the
// prototype has them (screens/c28-import-toasts--*, x59). Mounted once,
// in the frame, so a toast survives navigation. Each watched job polls
// GET /jobs/{id}; while it runs its toast is a loading toast, its title
// alone, with Cancel (POST /jobs/{id}/cancel, assumption 25 of
// https://github.com/nebari-dev/nebi/issues/740). When it ends, the keys
// of src/lib/jobs.ts for its type are invalidated and the toast says how:
// - completed: the screen's words, with "Open project" when the job made
//   or changed a project (c28), else "View job";
// - failed: the screen's title or "<type> failed", the error map's text
//   for its error_code and never the backend's raw message, "View job";
// - cancelled: "Job cancelled", "<type> on <project>. Nothing changed."
//   and no action (x59).

import { toast } from '@nebi/ui/components/ui/toast';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import type { Job } from '@/api/types';
import { useCancelJob, useJob } from '@/hooks/useJobs';
import { keysToInvalidate, runningTitle } from '@/lib/jobs';
import { isActiveStatus } from '@/lib/polling';
import { type JobMessages, useWatchedJobs } from '@/store/watchedJobs';
import { ENDED_TIMEOUT, endAction, endToast } from './endToast';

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
  const { pathname } = useLocation();
  const unwatch = useWatchedJobs((s) => s.unwatch);
  const cancel = useCancelJob();
  const toastId = useRef<string | null>(null);
  const navigateRef = useRef(navigate);
  navigateRef.current = navigate;
  const pathnameRef = useRef(pathname);
  pathnameRef.current = pathname;
  const cancelRef = useRef(cancel.mutate);
  cancelRef.current = cancel.mutate;

  // The running toast, once.
  // biome-ignore lint/correctness/useExhaustiveDependencies: added once per watched job.
  useEffect(() => {
    if (toastId.current) return;
    toastId.current = toast.add({
      // A toastId still open is taken over: add() updates it in place.
      id: messages?.toastId,
      type: 'loading',
      // The title alone, as the prototype's: the job's stage ("lock",
      // "install") is the backend's word, shown on the job's page.
      title: messages?.running ?? runningTitle(job),
      description: messages?.description,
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
    if (!end) {
      // The screen says nothing: a completed step leaves its toast to the
      // next one, and a failure shown at a field closes it.
      if (job.status !== 'completed') toast.close(toastId.current);
      unwatch(id);
      return;
    }
    const action = endAction(job, pathnameRef.current);
    toast.update(toastId.current, {
      ...end,
      // Each key is set, so nothing of the running toast is left over.
      actionProps: action
        ? {
            children: action.label,
            onClick: () => navigateRef.current(action.to),
          }
        : undefined,
      ...(action ? {} : { timeout: ENDED_TIMEOUT }),
    });
    unwatch(id);
  }, [ended]);

  return null;
}
