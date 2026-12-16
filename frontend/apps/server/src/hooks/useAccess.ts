import { useToastManager } from '@nebi/ui/components/ui/toast';
import type { Role } from '@nebi/ui/lib/roles';
import {
  type ShareChange,
  type ShareEntry,
  type ShareSubject,
  shareToastText,
  subjectLabel,
  undoOf,
} from '@nebi/ui/lib/sharing';
import {
  keepPreviousData,
  type QueryClient,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  type AccessList,
  type AccessWriteResult,
  accessApi,
} from '@/api/access';
import {
  accessRefusal,
  isApiError,
  isProjectGone,
  refusalMessage,
  SEARCH_MESSAGES,
} from '@/api/errors';
import type { Project, Subject } from '@/api/projects';
import { dropProject, projectKeys } from './useProjects';

const accessKeys = {
  /** Who has access to a project, and the caller's role on it. */
  project: (projectId: string) => ['projects', projectId, 'access'] as const,
  /** The users and the groups whose name holds the search. */
  search: (search: string) => ['subjects', search] as const,
};

/** How long the search waits after the last key before it asks the server. */
const SEARCH_DEBOUNCE_MS = 250;
/** How many users, and how many groups, a search shows. */
const SEARCH_LIMIT = 10;

/** Who has access to the project, read while the dialog is open. */
export function useAccess(projectId: string, enabled = true) {
  return useQuery({
    queryKey: accessKeys.project(projectId),
    queryFn: ({ signal }) => accessApi.list(projectId, signal),
    enabled,
  });
}

/** The shares as the dialog takes them. */
export function shareEntries(
  list: AccessList | undefined,
): ShareEntry[] | undefined {
  return list?.shares.map((share) => ({
    subject: share.subject,
    role: share.role,
  }));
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
 * GET /users and GET /groups with `search`, users first, after the typing
 * stops for SEARCH_DEBOUNCE_MS. Only those the server has seen can be found
 * (https://github.com/nebari-dev/nebi/issues/742, assumption 37).
 */
export function useSubjectSearch(text: string) {
  const typed = text.trim();
  const search = useDebounced(typed, SEARCH_DEBOUNCE_MS);
  const query = useQuery({
    queryKey: accessKeys.search(search),
    queryFn: async ({ signal }): Promise<ShareSubject[]> => {
      const [users, groups] = await Promise.all([
        accessApi.searchUsers({ search, limit: SEARCH_LIMIT }, signal),
        accessApi.searchGroups({ search, limit: SEARCH_LIMIT }, signal),
      ]);
      return [
        ...users.users.map((u) => ({
          kind: 'user' as const,
          id: u.id,
          name: u.username,
        })),
        ...groups.groups.map((g) => ({
          kind: 'group' as const,
          id: g.id,
          name: g.name,
        })),
      ];
    },
    enabled: search !== '',
    placeholderData: keepPreviousData,
    staleTime: 30_000,
  });
  return {
    results: typed && query.data ? query.data : [],
    loading: typed !== '' && (typed !== search || query.isFetching),
    error: query.isError ? refusalMessage(query.error, SEARCH_MESSAGES) : null,
  };
}

/** The owners of the project as the list shows them, from its shares. */
function ownersOf(list: AccessList): Subject[] {
  return list.shares
    .filter((share) => share.role === 'owner')
    .map((share) => share.subject);
}

/**
 * Puts what the access list says into the project list at once: the
 * owners column and the caller's role. The list is read again after.
 */
function patchProject(
  queryClient: QueryClient,
  projectId: string,
  list: AccessList,
) {
  queryClient.setQueryData<Project[]>(projectKeys.all, (projects) =>
    projects?.map((p) =>
      p.id === projectId
        ? { ...p, owners: ownersOf(list), role: list.role }
        : p,
    ),
  );
  void queryClient.invalidateQueries({ queryKey: projectKeys.all });
}

type Toasts = ReturnType<typeof useToastManager>;

/** What a read of the access list after a write found. */
type After =
  | { kind: 'read'; list: AccessList }
  | { kind: 'gone'; error: unknown }
  | { kind: 'unknown' };

/** The toast for a project the caller can no longer see. */
function goneToast(toasts: Toasts, project: Project, error: unknown) {
  const deleted = isApiError(error) && error.code === 'not_found';
  toasts.add({
    type: 'info',
    title: deleted ? 'Project no longer on the server' : 'No access',
    description: deleted
      ? `${project.name} was deleted from the server.`
      : `You no longer have access to ${project.name}.`,
  });
}

interface AccessWritesOptions {
  project: Project;
  /** Closes the dialog: the project is gone for the caller. */
  close: () => void;
}

/**
 * Give, change and remove access, each answering the access list after it
 * (no second read), the owners column updated, and the prototype's toast
 * with Undo
 * (https://github.com/nebari-dev/nebi/issues/742, assumption 39). A write
 * rejects with the words to show in the dialog. When the project turns out
 * to be gone for the caller (deleted, or their access removed, their own
 * removal included) the dialog closes and the row leaves the list.
 */
export function useAccessWrites({ project, close }: AccessWritesOptions) {
  const queryClient = useQueryClient();
  const toasts = useToastManager();
  const projectId = project.id;

  // The dialog's close changes with each render of its owner; gone() does
  // not, so an effect can call it once.
  const closeRef = useRef(close);
  closeRef.current = close;

  const gone = useCallback(
    (error: unknown, toast = true) => {
      closeRef.current();
      dropProject(queryClient, projectId);
      queryClient.removeQueries({ queryKey: accessKeys.project(projectId) });
      if (toast) goneToast(toasts, project, error);
    },
    [queryClient, projectId, project, toasts],
  );

  /** Reads the access list again, and puts it into the project list. */
  const refresh = useCallback(async (): Promise<After> => {
    try {
      const list = await queryClient.fetchQuery({
        queryKey: accessKeys.project(projectId),
        queryFn: ({ signal }) => accessApi.list(projectId, signal),
        staleTime: 0,
      });
      patchProject(queryClient, projectId, list);
      return { kind: 'read', list };
    } catch (error) {
      if (isProjectGone(error)) return { kind: 'gone', error };
      // The write is done; the list is read again when it can be.
      void queryClient.invalidateQueries({
        queryKey: accessKeys.project(projectId),
      });
      return { kind: 'unknown' };
    }
  }, [queryClient, projectId]);

  /**
   * One write, whose answer holds the list after it. A refusal that may
   * come from a change in between (the project deleted, the caller's role
   * lowered, the subject gone, another owner removed) reads the list
   * again: when the project is gone for the caller, the dialog closes and
   * the write resolves as `gone`; otherwise it rejects with the refusal's
   * words. An answer with no list means the caller removed the share that
   * let them view the project.
   */
  const write = useCallback(
    async (subject: ShareSubject, role: Role | null): Promise<After> => {
      let answer: AccessWriteResult;
      try {
        answer = role
          ? await accessApi.set(projectId, subject.kind, subject.id, role)
          : await accessApi.remove(projectId, subject.kind, subject.id);
      } catch (error) {
        if (
          isApiError(error) &&
          ['forbidden', 'not_found', 'last_owner'].includes(error.code)
        ) {
          const after = await refresh();
          if (after.kind === 'gone') {
            gone(after.error);
            return after;
          }
        }
        throw new Error(accessRefusal(error, subjectLabel(subject)));
      }
      const list = answer.access;
      if (!list) {
        // The caller removed their own share and can no longer see the
        // project.
        gone(undefined, false);
        toasts.add({
          type: 'success',
          title: 'Access removed',
          description: `You can no longer open ${project.name}.`,
        });
        return { kind: 'gone', error: undefined };
      }
      queryClient.setQueryData(accessKeys.project(projectId), list);
      patchProject(queryClient, projectId, list);
      return { kind: 'read', list };
    },
    [projectId, refresh, gone, toasts, project.name, queryClient],
  );

  const undo = useCallback(
    async (change: ShareChange) => {
      const { subject, role } = undoOf(change);
      try {
        await write(subject, role);
      } catch (error) {
        toasts.add({
          type: 'error',
          title: 'Couldn’t undo',
          description: error instanceof Error ? error.message : undefined,
        });
      }
    },
    [write, toasts],
  );

  /**
   * Writes the change, then says so, with Undo while the caller can still
   * change access.
   */
  const apply = useCallback(
    async (change: ShareChange) => {
      const after = await write(
        change.subject,
        change.kind === 'removed' ? null : change.role,
      );
      if (after.kind === 'gone') return;
      const canUndo = after.kind === 'read' && after.list.role === 'owner';
      toasts.add({
        type: 'success',
        ...shareToastText(change, project.name),
        actionProps: canUndo
          ? { children: 'Undo', onClick: () => void undo(change) }
          : undefined,
      });
    },
    [write, toasts, project.name, undo],
  );

  return {
    gone,
    give: (subject: ShareSubject, role: Role) =>
      apply({ kind: 'given', subject, role }),
    change: (subject: ShareSubject, role: Role, previous: Role) =>
      apply({ kind: 'changed', subject, role, previous }),
    remove: (subject: ShareSubject, previous: Role) =>
      apply({ kind: 'removed', subject, previous }),
  };
}
