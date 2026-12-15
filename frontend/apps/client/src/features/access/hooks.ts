// Who has access to a project on the server, and changing it, as the share
// dialog shows it (https://github.com/nebari-dev/nebi/issues/742, part 7).
// Built on the shared access API (src/api/access.ts) and its query keys
// (src/hooks/useAccess.ts). The client asks the server each time and
// caches nothing (assumption 40). The server decides every role: the
// dialog shows what it answered, and a refusal in the error map's words.
import { toast } from '@nebi/ui/components/ui/toast';
import type { Role } from '@nebi/ui/lib/roles';
import {
  type ShareChange,
  type ShareEntry,
  type ShareSubject,
  shareToastText,
  subjectLabel,
} from '@nebi/ui/lib/sharing';
import {
  keepPreviousData,
  type QueryClient,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { type AccessTarget, accessApi, type ServerAccess } from '@/api/access';
import { isApiError } from '@/api/errors';
import { serverProjectsApi } from '@/api/serverProjects';
import { syncApi } from '@/api/sync';
import { accessKeys } from '@/hooks/useAccess';
import { projectKeys } from '@/hooks/useProjects';
import { serverProjectKeys } from '@/hooks/useServerProjects';
import { syncKeys } from '@/hooks/useSync';
import { errorText } from '@/lib/errors';

/** How long the search waits after the last key before it asks the server. */
export const SEARCH_DEBOUNCE_MS = 250;
/** How many users, and how many groups, a search shows. */
export const SEARCH_LIMIT = 10;

const ROLES: readonly string[] = ['owner', 'edit', 'view'];

function roleOf(value: string | null | undefined): Role | null {
  return value && ROLES.includes(value) ? (value as Role) : null;
}

/** The shares as the dialog takes them; a share with a role it does not know is left out. */
export function shareEntries(
  access: ServerAccess | undefined,
): ShareEntry[] | undefined {
  if (!access) return undefined;
  const entries: ShareEntry[] = [];
  for (const share of access.shares ?? []) {
    const role = roleOf(share.role);
    const subject = share.subject;
    if (!role || !subject?.id) continue;
    entries.push({
      subject: {
        kind: subject.kind === 'group' ? 'group' : 'user',
        id: subject.id,
        name: subject.name ?? '',
      },
      role,
    });
  }
  return entries;
}

/**
 * The signed-in user's ID on the server, found by their username among the
 * user shares. The client API names the connection's username but not the
 * user's server ID, and a username names one user on a server.
 */
export function viewerIdOf(
  shares: ShareEntry[] | undefined,
  username: string | undefined,
): string | undefined {
  if (!username) return undefined;
  return shares?.find(
    (s) => s.subject.kind === 'user' && s.subject.name === username,
  )?.subject.id;
}

/** Who has access to the project, read while the dialog is open. */
export function useProjectAccess(target: AccessTarget, enabled: boolean) {
  return useQuery({
    queryKey: accessKeys.target(target),
    queryFn: ({ signal }) => accessApi.list(target, signal),
    enabled,
  });
}

function useDebounced(value: string, delay: number): string {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delay);
    return () => window.clearTimeout(timer);
  }, [value, delay]);
  return debounced;
}

/**
 * The people and groups to share with, for the text typed in the dialog:
 * GET /server/users and GET /server/groups with `search`, users first, at
 * most SEARCH_LIMIT of each, after the typing stops for
 * SEARCH_DEBOUNCE_MS. Only those the server has seen can be found
 * (assumption 37).
 */
export function useSubjectSearch(text: string) {
  const typed = text.trim();
  const search = useDebounced(typed, SEARCH_DEBOUNCE_MS);
  const query = useQuery({
    queryKey: [...accessKeys.all, 'subjects', search] as const,
    queryFn: async ({ signal }): Promise<ShareSubject[]> => {
      const [users, groups] = await Promise.all([
        accessApi.searchUsers({ search, limit: SEARCH_LIMIT }, signal),
        accessApi.searchGroups({ search, limit: SEARCH_LIMIT }, signal),
      ]);
      const subjects: ShareSubject[] = [];
      for (const u of (users.users ?? []).slice(0, SEARCH_LIMIT)) {
        if (u.id) {
          subjects.push({ kind: 'user', id: u.id, name: u.username ?? '' });
        }
      }
      for (const g of (groups.groups ?? []).slice(0, SEARCH_LIMIT)) {
        if (g.id) {
          subjects.push({ kind: 'group', id: g.id, name: g.name ?? '' });
        }
      }
      return subjects;
    },
    enabled: search !== '',
    placeholderData: keepPreviousData,
  });
  const current = typed !== '' && typed === search;
  return {
    results: current && query.data ? query.data : [],
    loading: typed !== '' && (!current || query.isFetching),
    error: current && query.isError ? errorText(query.error) : null,
  };
}

/**
 * Whether a refusal may come from a change made in between (the project
 * deleted, the caller's role lowered, another owner removed): the list is
 * read again so the dialog shows the server's state.
 */
function mayBeStale(error: unknown): boolean {
  return (
    isApiError(error) &&
    ['forbidden', 'not_found', 'last_owner'].includes(error.code)
  );
}

/** Whether a read of the list says the caller can no longer see the project. */
function isLockedOut(error: unknown): boolean {
  return (
    isApiError(error) &&
    (error.code === 'forbidden' ||
      (error.code === 'not_found' &&
        typeof error.details.subject_id !== 'string'))
  );
}

/**
 * Reads the server's state again after a write that touched an owner or
 * the caller's own access: the owners and the role in this machine's copy
 * of the server project list, and, for a local project, its link, which
 * says denied or gone once the caller can no longer see the project. The
 * errors are the pages' to show, from their own reads.
 */
async function refreshAround(queryClient: QueryClient, target: AccessTarget) {
  const reads: Promise<unknown>[] = [serverProjectsApi.refresh()];
  const local = target.local;
  if (local !== undefined) {
    reads.push(
      syncApi
        .refresh(local)
        .then((sync) =>
          queryClient.setQueryData(syncKeys.project(local), sync),
        ),
    );
  }
  await Promise.allSettled(reads);
  await Promise.all([
    queryClient.invalidateQueries({ queryKey: serverProjectKeys.all }),
    queryClient.invalidateQueries({ queryKey: projectKeys.all }),
    queryClient.invalidateQueries({ queryKey: syncKeys.all }),
  ]);
}

/** What a read of the list after a write found. */
type After =
  | { kind: 'read'; access: ServerAccess }
  | { kind: 'locked_out' }
  | { kind: 'unknown' };

interface AccessWritesOptions {
  target: AccessTarget;
  projectName: string;
  /** The caller's ID on the server, to tell their own share. */
  viewerId: string | undefined;
  /** Closes the dialog: the caller removed their own access. */
  close: () => void;
}

/**
 * Give, change and remove access. Each write is followed by a read of the
 * list, so the dialog shows what the server has, and by the prototype's
 * toast with Undo (assumption 39) while the caller can still change
 * access. A refused write rejects with the error map's words, which the
 * dialog shows under the field or on the row, and no toast says it went
 * through. Removing your own access closes the dialog, and its toast has
 * no Undo.
 */
export function useAccessWrites({
  target: given,
  projectName,
  viewerId,
  close,
}: AccessWritesOptions) {
  const queryClient = useQueryClient();
  const closeRef = useRef(close);
  closeRef.current = close;
  // The caller builds the target each render; its ID names it.
  const local = given.local;
  const server = given.server;
  const target = useMemo<AccessTarget>(
    () => (local !== undefined ? { local } : { server: server ?? '' }),
    [local, server],
  );

  /** Reads the list again, into the dialog. */
  const reread = useCallback(async (): Promise<After> => {
    try {
      const access = await queryClient.fetchQuery({
        queryKey: accessKeys.target(target),
        queryFn: ({ signal }) => accessApi.list(target, signal),
        staleTime: 0,
      });
      return { kind: 'read', access };
    } catch (error) {
      return isLockedOut(error) ? { kind: 'locked_out' } : { kind: 'unknown' };
    }
  }, [queryClient, target]);

  /**
   * One write. Resolves with the role the subject had before it (null: no
   * share), as the server answered it for a PUT and as the dialog showed
   * it for a DELETE, and whether anything changed. A refusal rejects with
   * the error map's words, after the list is read again when the refusal
   * may come from a change made in between.
   */
  const write = useCallback(
    async (
      subject: ShareSubject,
      role: Role | null,
      shown: Role | null,
    ): Promise<{ previous: Role | null; changed: boolean }> => {
      try {
        if (role) {
          const answer = await accessApi.set(target, subject.kind, subject.id, {
            role,
          });
          return {
            previous: roleOf(answer.previous_role),
            changed: answer.changed !== false,
          };
        }
        await accessApi.remove(target, subject.kind, subject.id);
        return { previous: shown, changed: true };
      } catch (error) {
        if (mayBeStale(error)) await reread();
        throw new Error(errorText(error));
      }
    },
    [target, reread],
  );

  /**
   * After a write that went through: the list again, and the owners, the
   * caller's role and the link when the write touched an owner or the
   * caller's own access, or the caller lost the project.
   */
  const settle = useCallback(
    async (wide: boolean): Promise<After> => {
      const after = await reread();
      if (wide || after.kind === 'locked_out') {
        void refreshAround(queryClient, target);
      }
      return after;
    },
    [reread, queryClient, target],
  );

  const isMine = useCallback(
    (subject: ShareSubject) =>
      subject.kind === 'user' && subject.id === viewerId,
    [viewerId],
  );

  /** Puts back the role the subject had before a change (null: no share). */
  const undo = useCallback(
    async (subject: ShareSubject, back: Role | null, now: Role | null) => {
      try {
        await write(subject, back, now);
        await settle(isMine(subject) || back === 'owner' || now === 'owner');
      } catch (error) {
        toast.add({
          type: 'error',
          title: 'Couldn’t undo',
          description: error instanceof Error ? error.message : undefined,
        });
      }
    },
    [write, settle, isMine],
  );

  const apply = useCallback(
    async (change: ShareChange) => {
      const { subject } = change;
      const role = change.kind === 'removed' ? null : change.role;
      const shown = change.kind === 'given' ? null : change.previous;
      const { previous, changed } = await write(subject, role, shown);
      if (!changed) {
        // The subject already had the role: nothing was written, so no
        // toast says something changed, and there is nothing to undo.
        await reread();
        toast.add({
          type: 'info',
          title: 'Nothing changed',
          description: `${subjectLabel(subject)} already had this role.`,
        });
        return;
      }
      const mine = isMine(subject);
      const after = await settle(
        mine || role === 'owner' || previous === 'owner',
      );
      if (mine && role === null && after.kind === 'locked_out') {
        // The caller removed their own share and can no longer see the
        // project: the dialog closes, with nothing to undo from here.
        closeRef.current();
        queryClient.removeQueries({ queryKey: accessKeys.target(target) });
        toast.add({
          type: 'success',
          title: 'Access removed',
          description: `You can no longer open ${projectName}.`,
        });
        return;
      }
      const canUndo = after.kind === 'read' && after.access.can_manage === true;
      toast.add({
        type: 'success',
        ...shareToastText(change, projectName),
        actionProps: canUndo
          ? {
              children: 'Undo',
              onClick: () => void undo(subject, previous, role),
            }
          : undefined,
      });
    },
    [write, reread, settle, undo, isMine, projectName, queryClient, target],
  );

  return {
    give: (subject: ShareSubject, role: Role) =>
      apply({ kind: 'given', subject, role }),
    change: (subject: ShareSubject, role: Role, previous: Role) =>
      apply({ kind: 'changed', subject, role, previous }),
    remove: (subject: ShareSubject, previous: Role) =>
      apply({ kind: 'removed', subject, previous }),
  };
}
