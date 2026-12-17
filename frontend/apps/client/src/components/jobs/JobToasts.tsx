// The toasts of the watched jobs (src/store/watchedJobs.ts), as the
// prototype has them (screens/c28-import-toasts--*, x59). Mounted once,
// in the frame, so a toast survives navigation. Each watched job polls
// GET /jobs/{id}; while it runs its toast is a loading toast, its title
// alone, with Cancel (POST /jobs/{id}/cancel, assumption 25 of
// https://github.com/nebari-dev/nebi/issues/740). When it ends, the keys
// of src/lib/jobs.ts for its type are invalidated and the toast says how:
// - completed: the screen's words, with the screen's action ("Push to
//   server", c17), or "Open project" when the job made or changed a
//   project (c28), else "View job";
// - failed: the screen's title or "<type> failed", the error map's text
//   for its error_code and never the backend's raw message, "View job";
// - cancelled: "Job cancelled", "<type> on <project>. Nothing changed."
//   and no action (x59).
// A screen may also hand the toast off before the job ends (handOff of
// JobMessages): the toast then says the screen's words and goes, and only
// an end other than completed raises another toast. A running toast the
// user dismissed is gone too: a failure then raises a toast of its own,
// and any other end says nothing more.

import { toast } from '@nebi/ui/components/ui/toast';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { useNavigate } from 'react-router-dom';
import type { Job } from '@/api/types';
import { useCurrentPathname } from '@/hooks/useCurrentPathname';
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
  const currentPathname = useCurrentPathname();
  const unwatch = useWatchedJobs((s) => s.unwatch);
  const cancel = useCancelJob();
  const toastId = useRef<string | null>(null);
  const navigateRef = useRef(navigate);
  navigateRef.current = navigate;
  const pathnameRef = useRef(currentPathname);
  pathnameRef.current = currentPathname;
  const cancelRef = useRef(cancel.mutate);
  cancelRef.current = cancel.mutate;
  const handedOff = useRef(false);
  const dismissed = useRef(false);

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
      // Set by the Dismiss button too: an update to a closed toast shows
      // nothing, so the end has to know.
      onClose: () => {
        dismissed.current = true;
      },
      actionProps:
        job.type === 'delete_files'
          ? undefined
          : {
              children: 'Cancel',
              onClick: () => cancelRef.current(id),
            },
    });
  }, [id]);

  // Handed off while it runs.
  const handOff = isActiveStatus(job.status)
    ? (messages?.handOff?.(job) ?? null)
    : null;
  // biome-ignore lint/correctness/useExhaustiveDependencies: hands off once.
  useEffect(() => {
    if (!handOff || handedOff.current || !toastId.current) return;
    handedOff.current = true;
    toast.update(toastId.current, {
      type: 'success',
      title: handOff.title,
      description: handOff.description,
      actionProps: undefined,
      timeout: ENDED_TIMEOUT,
    });
  }, [!!handOff]);

  // The end.
  const ended = !isActiveStatus(job.status);
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs when the job ends.
  useEffect(() => {
    if (!ended || !toastId.current) return;
    for (const queryKey of keysToInvalidate(job)) {
      void queryClient.invalidateQueries({ queryKey });
    }
    if (job.status === 'completed') {
      messages?.onCompleted?.(job, {
        pathname: pathnameRef.current(),
        navigate: (to) => navigateRef.current(to),
      });
    }
    if (handedOff.current && job.status === 'completed') {
      unwatch(id);
      return;
    }
    const words = endToast(job, messages);
    if (!words) {
      // The screen says nothing: a completed step leaves its toast to the
      // next one, and a failure shown at a field closes it.
      if (job.status !== 'completed') toast.close(toastId.current);
      unwatch(id);
      return;
    }
    const action =
      words.action !== undefined
        ? words.action
        : endAction(job, pathnameRef.current());
    const actionProps = action
      ? 'to' in action
        ? {
            children: action.label,
            onClick: () => navigateRef.current(action.to),
          }
        : {
            children: action.label,
            onClick: () =>
              action.onClick({
                navigate: (to) => navigateRef.current(to),
              }),
          }
      : undefined;
    const ending = {
      type: words.type,
      title: words.title,
      description: words.description,
      // Each key is set, so nothing of the running toast is left over.
      actionProps,
      ...(action ? {} : { timeout: ENDED_TIMEOUT }),
    };
    // A handed-off toast is gone: the end is a toast of its own. So is a
    // dismissed one, but only a failure is worth raising again.
    if (handedOff.current) toast.add(ending);
    else if (dismissed.current) {
      if (job.status === 'failed') toast.add(ending);
    } else toast.update(toastId.current, ending);
    unwatch(id);
  }, [ended]);

  return null;
}
