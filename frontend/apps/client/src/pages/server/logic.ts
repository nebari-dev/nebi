// What the Server page decides without drawing anything: the words of a
// failed connect, the sign-in code's countdown, an import that runs, and
// the order of the rows.
import { isApiError } from '@/api/errors';
import { typedHost } from '@/features/server-import/format';
import type { ServerProject } from '@/features/server-import/ImportServerProjectDialog';
import type { PendingImportState } from '@/features/server-import/pending';
import { errorText } from '@/lib/errors';
import { isActiveStatus } from '@/lib/polling';
import type { ServerProjectsListState } from '@/store/listState';

/**
 * Why a connect or a sign-in failed, in the prototype's words where it has
 * them (they name the host), else the error map's.
 */
export function connectErrorText(error: unknown, typed: string): string {
  if (!isApiError(error)) return errorText(error);
  const host =
    typeof error.details.host === 'string' && error.details.host
      ? error.details.host
      : typedHost(typed);
  switch (error.code) {
    case 'invalid_server_url':
      return 'That doesn’t look like a server address. Try nebi.example.com.';
    case 'server_unreachable':
      return `Couldn’t reach ${host}. Check the address and your network, then try again.`;
    case 'unsupported_server':
      return `${host} answered, but it isn’t a Nebi server this app can use.`;
    case 'secret_store_not_configured':
      return 'This machine has no keyring to keep the sign-in in. Set NEBI_SECRETS_KEY, then try again.';
    default:
      return errorText(error);
  }
}

/** A server project's row, with an import this window started. */
export interface ServerRow {
  project: ServerProject;
  /** An import of it runs and has not linked its copy yet: "Importing…". */
  importing: boolean;
  /**
   * The import is over as far as the row goes (the list names its copy,
   * or it failed and left nothing): the window can forget it.
   */
  settled: boolean;
}

/**
 * A server project's row with a pending import of it folded in. Until the
 * server's list names the new copy, the row reads the import: while its
 * job runs and the copy is still being created (or not listed here yet)
 * it is importing; once the copy exists here (installing, or done) it
 * counts as a copy on this machine, as the list will name it. An import
 * that failed before it made the copy leaves the row as it was.
 */
export function withPendingImport(
  project: ServerProject,
  pending: PendingImportState | undefined,
  localStates: Map<string, string | undefined>,
): ServerRow {
  const copies = project.local_projects ?? [];
  if (!pending) return { project, importing: false, settled: false };
  if (copies.some((c) => c.id === pending.localId)) {
    return { project, importing: false, settled: true };
  }
  const state = localStates.get(pending.localId);
  const exists = localStates.has(pending.localId);
  const running =
    pending.status === undefined || isActiveStatus(pending.status);
  if (running && (!exists || state === 'creating')) {
    return { project, importing: true, settled: false };
  }
  // A completed import made its copy even if this window has not read the
  // project list since; one that failed without a copy here left nothing.
  if (!exists && pending.status !== 'completed') {
    return { project, importing: false, settled: true };
  }
  const copy = { id: pending.localId, name: pending.name };
  return {
    project: {
      ...project,
      local_projects: [...copies, copy].sort((a, b) =>
        (a.name ?? '').localeCompare(b.name ?? ''),
      ),
    },
    importing: false,
    settled: false,
  };
}

/** m:ss of the time left. */
export function countdown(ms: number): string {
  const seconds = Math.max(0, Math.floor(ms / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}

const pushedAt = (project: ServerProject) => {
  const time = project.latest_pushed_at
    ? new Date(project.latest_pushed_at).getTime()
    : Number.NaN;
  return Number.isNaN(time) ? null : time;
};

/**
 * The rows in the list's order. Project sorts by name, ignoring case;
 * Latest version by when it was pushed, the most recent first when
 * ascending, as the prototype does. A row with no push time sorts last
 * either way.
 */
export function sortServerProjects(
  projects: ServerProject[],
  sort: ServerProjectsListState['sort'],
): ServerProject[] {
  const sign = sort.direction === 'asc' ? 1 : -1;
  return [...projects].sort((a, b) => {
    if (sort.column === 'latest') {
      const [x, y] = [pushedAt(a), pushedAt(b)];
      if (x === null || y === null) {
        if (x === y) return 0;
        return x === null ? 1 : -1;
      }
      return sign * (y - x);
    }
    const [x, y] = [(a.name ?? '').toLowerCase(), (b.name ?? '').toLowerCase()];
    return sign * (x < y ? -1 : x > y ? 1 : 0);
  });
}
