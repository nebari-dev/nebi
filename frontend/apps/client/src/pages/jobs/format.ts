// How the Jobs pages write times, as the prototype does: "Just now",
// "30 min ago", "Yesterday" or "12 Dec" in the list; "15 Dec, 11:34" on a
// job's page; and a duration as "42s", "1m 12s" or "1h 05m".

import type { Job } from '@/api/types';

/** An empty cell, as the prototype and the projects list write it: an em dash. */
export const EMPTY = '\u2014';

/** What the Jobs pages call the project of a job whose project is gone. */
export const DELETED_PROJECT = 'Deleted project';

/**
 * The project of a job in words: the name the job carries, which it keeps
 * after the project is deleted, then marked "(deleted)"; "Deleted project"
 * for a job that carries none. Never the project's ID.
 */
export function jobProjectName(
  job: Pick<Job, 'project_name'>,
  gone: boolean,
): string {
  if (!job.project_name) return DELETED_PROJECT;
  return gone ? `${job.project_name} (deleted)` : job.project_name;
}

/**
 * A failed job's log as its page shows it: the job's own message, which
 * the banner leaves to the log, is its last line unless the log has it.
 */
export function logWithError(
  text: string,
  job: Pick<Job, 'status' | 'error'>,
): string {
  const error = job.status === 'failed' ? (job.error ?? '').trim() : '';
  if (!error || text.includes(error)) return text;
  const line = `[nebi] ${error}\n`;
  return text === '' || text.endsWith('\n')
    ? `${text}${line}`
    : `${text}\n${line}`;
}

const MONTHS = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;

const time = (iso: string | undefined | null) =>
  iso ? new Date(iso).getTime() : Number.NaN;

/** When something happened, relative to now: "Just now", "5 hours ago". */
export function relativeTime(iso: string, now: number): string {
  const at = time(iso);
  if (Number.isNaN(at)) return '';
  const seconds = (now - at) / 1000;
  if (seconds < 60) return 'Just now';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  const midnight = new Date(now);
  midnight.setHours(0, 0, 0, 0);
  if (at >= midnight.getTime()) {
    return hours === 1 ? '1 hour ago' : `${hours} hours ago`;
  }
  if (at >= midnight.getTime() - 24 * HOUR) return 'Yesterday';
  const date = new Date(at);
  return `${date.getDate()} ${MONTHS[date.getMonth()]}`;
}

/** A date and time: "15 Dec, 11:34". */
export function dateTime(iso: string): string {
  const date = new Date(iso);
  const hh = String(date.getHours()).padStart(2, '0');
  const mm = String(date.getMinutes()).padStart(2, '0');
  return `${date.getDate()} ${MONTHS[date.getMonth()]}, ${hh}:${mm}`;
}

/** A length of time: "42s", "1m 12s", "1h 05m". */
export function formatDuration(ms: number): string {
  const seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    return `${minutes}m ${String(seconds % 60).padStart(2, '0')}s`;
  }
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, '0')}m`;
}

/**
 * How long a job ran, or has run so far: null until it starts, and for a
 * job cancelled while it waited.
 */
export function jobDuration(
  job: Pick<Job, 'started_at' | 'finished_at'>,
  now: number,
): string | null {
  const started = time(job.started_at);
  if (Number.isNaN(started)) return null;
  const finished = time(job.finished_at);
  return formatDuration((Number.isNaN(finished) ? now : finished) - started);
}

/** When the list says a job started: its start, or when it was queued. */
export function listedStart(
  job: Pick<Job, 'started_at' | 'created_at'>,
): string | undefined {
  return job.started_at ?? job.created_at ?? undefined;
}
