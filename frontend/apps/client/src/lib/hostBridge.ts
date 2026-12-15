// The host bridge: what the client UI tells the page that frames it
// (https://github.com/nebari-dev/nebi/issues/746, assumptions 20 and 24).
//
// nebi-web started with --allowed-origin may be framed by pages of those
// origins, behind the host's reverse proxy (JupyterLab through
// jupyter-server-proxy is the one host today). The bridge only sends: when
// a job completes, the framed UI posts one message to window.parent,
//
//   { type: 'nebi:job-completed', jobType: 'install', status: 'completed',
//     projectId: '1f0e3c2b-…' }
//
// with each allowed origin of GET /capabilities as the target origin, so a
// parent of any other origin receives nothing. The target is never "*".
// The message carries IDs and types only: no path, no name, no log line and
// no credential. The UI listens for no message; a host opens a screen by
// URL and calls the client API itself for anything else (assumption 21).
// An unframed UI, the desktop window and a nebi-web without allowed
// origins post nothing. The watching is features/embedding/HostBridge.tsx.

import type { Job } from '@/api/types';

/** The type of the one message, as the old app sent it. */
export const JOB_COMPLETED = 'nebi:job-completed';

/** The message sent when a job completes; its fields are all it carries. */
export interface JobCompletedMessage {
  type: typeof JOB_COMPLETED;
  /** The job's type, a job type of the client API, such as install. */
  jobType: string;
  /** Always completed: a failed or cancelled job is not reported. */
  status: 'completed';
  /** The ID of the project the job worked on. */
  projectId: string;
}

/** Whether the page is framed: its window has a parent. */
export function isFramed(win: Window = window): boolean {
  return win.parent !== win;
}

/**
 * The origins to post to: each allowed origin that is an http or https
 * origin as a browser writes it (scheme://host[:port], nothing else), once.
 * Anything else, "*" above all, is dropped, so no message is ever posted
 * to a target the server did not name.
 */
export function targetOrigins(
  allowed: readonly string[] | null | undefined,
): string[] {
  const origins: string[] = [];
  for (const candidate of allowed ?? []) {
    let url: URL;
    try {
      url = new URL(candidate);
    } catch {
      continue;
    }
    if (url.protocol !== 'http:' && url.protocol !== 'https:') continue;
    if (url.origin !== candidate || origins.includes(candidate)) continue;
    origins.push(candidate);
  }
  return origins;
}

/** The message for a completed job: its type and project ID, nothing else. */
export function jobCompletedMessage(job: Job): JobCompletedMessage {
  return {
    type: JOB_COMPLETED,
    jobType: job.type ?? '',
    status: 'completed',
    projectId: job.project_id ?? '',
  };
}

/** Posts message to the parent window, once per target origin. */
export function postToHost(
  message: JobCompletedMessage,
  origins: readonly string[],
  win: Window = window,
): void {
  if (!isFramed(win)) return;
  for (const origin of origins) {
    if (origin === '*') continue;
    win.parent.postMessage(message, origin);
  }
}

/**
 * Follows the job list as it is read again: each call takes the list as
 * last read and returns the jobs that completed since the call before.
 * The first list is the baseline and returns none, so a job that ended
 * before the page was opened is not reported; a job seen first as already
 * completed after that (it started and ended between two reads) is.
 */
export function completionTracker(): (jobs: readonly Job[]) => Job[] {
  let seen: Map<string, string | undefined> | undefined;
  return (jobs) => {
    const now = new Map(jobs.map((job) => [job.id ?? '', job.status]));
    if (seen === undefined) {
      seen = now;
      return [];
    }
    const before = seen;
    seen = now;
    return jobs.filter(
      (job) =>
        job.id !== undefined &&
        job.status === 'completed' &&
        before.get(job.id) !== 'completed',
    );
  };
}
