// What the Server page decides without drawing anything: the words of a
// failed connect, the sign-in code's countdown and the order of the rows.
import { isApiError } from '@/api/errors';
import { typedHost } from '@/features/server-import/format';
import type { ServerProject } from '@/features/server-import/ImportServerProjectDialog';
import { errorText } from '@/lib/errors';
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
