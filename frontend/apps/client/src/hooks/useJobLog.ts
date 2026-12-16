// A job's output, read the way the window can (assumption 39 of
// https://github.com/nebari-dev/nebi/issues/740). The browser follows
// GET /jobs/{id}/logs/stream (server-sent events: log, skipped, done) and
// resumes with Last-Event-ID by itself. The desktop window cannot hold a
// stream open, so it polls GET /jobs/{id} and reads GET /jobs/{id}/logs
// again while the job runs, and once more when it ends. isDesktopWindow()
// in useSystem.ts is the one function that decides.

import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useState } from 'react';
import { jobsApi } from '@/api/jobs';
import type { Job } from '@/api/types';
import { isActiveStatus, POLL_INTERVALS } from '@/lib/polling';
import { jobKeys, useJob } from './useJobs';
import { isDesktopWindow, useCapabilities } from './useSystem';

export interface JobLog {
  /** The output read so far. */
  text: string;
  /** Bytes the stream dropped at the start (the log keeps its last 1 MiB). */
  skippedBytes: number;
  /** The job, as last read; undefined until the first read. */
  job: Job | undefined;
  /** Whether the job ended and its output is complete. */
  done: boolean;
  /** How the output is read: 'stream' in the browser, 'poll' in the desktop window. */
  mode: 'stream' | 'poll' | undefined;
  error: unknown;
}

export function useJobLog(id: string): JobLog {
  const capabilities = useCapabilities();
  const mode = capabilities.data
    ? isDesktopWindow(capabilities.data)
      ? 'poll'
      : 'stream'
    : undefined;
  const streamed = useStreamedLog(id, mode === 'stream');
  const polled = usePolledLog(id, mode === 'poll');
  const log = mode === 'poll' ? polled : streamed;
  return { ...log, mode, error: log.error ?? capabilities.error };
}

function useStreamedLog(id: string, enabled: boolean) {
  const queryClient = useQueryClient();
  const [state, setState] = useState<{
    text: string;
    skippedBytes: number;
    job: Job | undefined;
    done: boolean;
    error: unknown;
  }>({ text: '', skippedBytes: 0, job: undefined, done: false, error: null });

  useEffect(() => {
    if (!enabled) return;
    setState({
      text: '',
      skippedBytes: 0,
      job: undefined,
      done: false,
      error: null,
    });
    const source = new EventSource(jobsApi.logStreamUrl(id));
    source.addEventListener('log', (event) => {
      const chunk = JSON.parse((event as MessageEvent<string>).data) as string;
      setState((s) => ({ ...s, text: s.text + chunk }));
    });
    source.addEventListener('skipped', (event) => {
      const bytes = Number((event as MessageEvent<string>).data) || 0;
      setState((s) => ({ ...s, skippedBytes: s.skippedBytes + bytes }));
    });
    source.addEventListener('done', (event) => {
      const job = JSON.parse((event as MessageEvent<string>).data) as Job;
      source.close();
      queryClient.setQueryData(jobKeys.detail(id), job);
      setState((s) => ({ ...s, job, done: true }));
    });
    source.onerror = () => {
      // EventSource reconnects by itself, resuming at the last event. A
      // closed source (the job is unknown, the session over) stays closed.
      if (source.readyState === EventSource.CLOSED) {
        setState((s) => ({ ...s, error: new Error('The log stream closed.') }));
      }
    };
    return () => source.close();
  }, [id, enabled, queryClient]);

  // The job itself, for its status while the stream runs.
  const job = useJob(enabled ? id : undefined);
  return {
    ...state,
    job: state.job ?? job.data,
    error: state.error ?? job.error,
  };
}

function usePolledLog(id: string, enabled: boolean) {
  const job = useJob(enabled ? id : undefined);
  const running = job.data ? isActiveStatus(job.data.status) : true;
  const logs = useQuery({
    queryKey: [...jobKeys.logs(id), job.data?.status ?? null],
    queryFn: ({ signal }) => jobsApi.logs(id, signal),
    enabled: enabled && !!job.data,
    refetchInterval: running ? POLL_INTERVALS.log : false,
    placeholderData: (previous) => previous,
  });
  return {
    text: logs.data ?? '',
    skippedBytes: 0,
    job: job.data,
    done: !!job.data && !running && logs.isFetched && !logs.isPlaceholderData,
    error: job.error ?? logs.error,
  };
}
