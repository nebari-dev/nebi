// The imports this window started from the server, by server project, until
// the server's project list names the new copy. The list links a copy to
// its server project only once the import has written the link (step 5 of
// ImportServerProject in internal/client/sdk/server/import.go), so until
// then the row learns of the import from here: it shows "Importing…" and
// cannot start a second one (screens/c28-import-toasts--t0). Not server
// data; a reload clears it, as it clears the jobs this window watches.
import { useQueries } from '@tanstack/react-query';
import { create } from 'zustand';
import { jobsApi } from '@/api/jobs';
import type { JobStatus } from '@/api/types';
import { jobKeys } from '@/hooks/useJobs';
import { isActiveStatus, POLL_INTERVALS } from '@/lib/polling';

/** An import started here, by the local project it creates. */
export interface PendingImport {
  /** The new local project's ID, from the import's answer. */
  localId: string;
  /** Its name on this machine. */
  name: string;
  /** The server_import job. */
  jobId: string;
}

interface PendingImportsState {
  byServerProject: Record<string, PendingImport>;
  add: (serverProjectId: string, pending: PendingImport) => void;
  remove: (serverProjectId: string) => void;
}

export const usePendingImports = create<PendingImportsState>((set) => ({
  byServerProject: {},
  add: (serverProjectId, pending) =>
    set((s) => ({
      byServerProject: { ...s.byServerProject, [serverProjectId]: pending },
    })),
  remove: (serverProjectId) =>
    set((s) => {
      const { [serverProjectId]: _, ...rest } = s.byServerProject;
      return { byServerProject: rest };
    }),
}));

/** Clears what the store remembers, for the tests. */
export function resetPendingImports() {
  usePendingImports.setState({ byServerProject: {} });
}

/** A pending import and how its job stands, as the Server page reads it. */
export interface PendingImportState extends PendingImport {
  /** The job's status; undefined until it is read. */
  status?: JobStatus;
}

/**
 * The pending imports with their jobs' status, by server project. Each job
 * is read with the key and the interval useJob reads it with, so the frame's
 * job toast and the page share one request.
 */
export function usePendingImportStates(): Map<string, PendingImportState> {
  const byServerProject = usePendingImports((s) => s.byServerProject);
  const entries = Object.entries(byServerProject);
  const jobs = useQueries({
    queries: entries.map(([, pending]) => ({
      queryKey: jobKeys.detail(pending.jobId),
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        jobsApi.get(pending.jobId, signal),
      refetchInterval: (query: { state: { data?: { status?: JobStatus } } }) =>
        query.state.data && !isActiveStatus(query.state.data.status)
          ? false
          : POLL_INTERVALS.jobRunning,
    })),
  });
  return new Map(
    entries.map(([serverProjectId, pending], i) => [
      serverProjectId,
      { ...pending, status: jobs[i]?.data?.status },
    ]),
  );
}
