// Why the project header's "Share" is disabled (part 7 of
// https://github.com/nebari-dev/nebi/issues/742). Pure; its cases are
// tested through the page in features/access/ManageAccessDialog.test.tsx.
import type { ProjectDetail } from '@/api/types';
import type { ServerActions } from '@/hooks/useServerActions';
import { ERROR_TEXT } from '@/lib/errors';

/** The prototype's tooltip on a project that has no server link. */
export const NOT_PUSHED = 'Push this project to the server to share it.';

/**
 * Why Share is disabled, or nothing when it is offered: the project is not
 * pushed (to the connected server), the server is unavailable (the shared
 * hook's words), or the link's last refresh found the server project
 * deleted or no longer shared with the user (the error map's words).
 */
export function shareDisabledReason(
  project: Pick<ProjectDetail, 'server_links'> | undefined,
  server: ServerActions,
): string | undefined {
  const links = project?.server_links ?? [];
  if (links.length === 0) return NOT_PUSHED;
  if (!server.available) return server.reason;
  const active = links.find((l) => l.active);
  if (!active) return NOT_PUSHED;
  if (active.status === 'gone') return ERROR_TEXT.server_project_gone;
  if (active.status === 'denied') return ERROR_TEXT.server_denied;
  return undefined;
}
