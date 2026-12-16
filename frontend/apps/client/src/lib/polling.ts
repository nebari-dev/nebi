// How often the app reads again. Every interval is here, and every query
// that polls takes its refetchInterval from pollEvery(). TanStack Query
// stops a refetchInterval while the page is hidden
// (refetchIntervalInBackground is false by default), so the app reads
// again only while visible; it polls faster while a job runs.

export const POLL_INTERVALS = {
  /** A list or a page with nothing running: the projects, a project, the server. */
  idle: 10_000,
  /** While a job of the thing on screen runs. */
  jobRunning: 1_000,
  /** The desktop window's log reader, which cannot stream. */
  log: 1_000,
  /** The server's project list and sync state, which cost a server call to refresh. */
  server: 30_000,
} as const;

export type PollKind = keyof typeof POLL_INTERVALS;

/** A refetchInterval for the kind of read. */
export function pollEvery(kind: PollKind): number {
  return POLL_INTERVALS[kind];
}

/**
 * A refetchInterval that polls at jobRunning while running(data) is true
 * and at the idle kind otherwise: pass it to useQuery as refetchInterval.
 */
export function pollFasterWhile<T>(
  running: (data: T | undefined) => boolean,
  idle: PollKind = 'idle',
): (query: { state: { data: T | undefined } }) => number {
  return (query) =>
    running(query.state.data)
      ? POLL_INTERVALS.jobRunning
      : POLL_INTERVALS[idle];
}

/** Whether a job's status means it still runs. */
export function isActiveStatus(status: string | undefined | null): boolean {
  return status === 'pending' || status === 'running';
}
