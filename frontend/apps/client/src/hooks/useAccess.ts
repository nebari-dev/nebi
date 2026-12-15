// Access to a project on the server, by a local project or by a server
// project, and searching users and groups. The pattern is described in
// useProjects.ts.

import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import type { AccessTarget, SetAccessRequest, SubjectKind } from '@/api/access';
import { accessApi } from '@/api/access';
import { serverProjectKeys } from './useServerProjects';

export const accessKeys = {
  all: ['access'] as const,
  target: (target: AccessTarget) =>
    [
      ...accessKeys.all,
      target.local !== undefined ? 'local' : 'server',
      target.local ?? target.server,
    ] as const,
  users: (search: string) => [...accessKeys.all, 'users', search] as const,
  groups: (search: string) => [...accessKeys.all, 'groups', search] as const,
};

/** Who has access, by GET /projects/{id}/access or /server/projects/{id}/access. */
export function useAccess(target: AccessTarget) {
  return useQuery({
    queryKey: accessKeys.target(target),
    queryFn: ({ signal }) => accessApi.list(target, signal),
  });
}

/** GET /server/users. */
export function useUserSearch(search: string) {
  return useQuery({
    queryKey: accessKeys.users(search),
    queryFn: ({ signal }) => accessApi.searchUsers({ search }, signal),
    enabled: search.trim() !== '',
    placeholderData: keepPreviousData,
  });
}

/** GET /server/groups. */
export function useGroupSearch(search: string) {
  return useQuery({
    queryKey: accessKeys.groups(search),
    queryFn: ({ signal }) => accessApi.searchGroups({ search }, signal),
    enabled: search.trim() !== '',
    placeholderData: keepPreviousData,
  });
}

function useInvalidateAccess() {
  const queryClient = useQueryClient();
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: accessKeys.all }),
      queryClient.invalidateQueries({ queryKey: serverProjectKeys.all }),
    ]);
}

/** PUT .../access/{kind}/{subject_id}. */
export function useSetAccess(target: AccessTarget) {
  const onSuccess = useInvalidateAccess();
  return useMutation({
    mutationFn: ({
      kind,
      subjectId,
      ...body
    }: SetAccessRequest & { kind: SubjectKind; subjectId: string }) =>
      accessApi.set(target, kind, subjectId, body),
    onSuccess,
  });
}

/** DELETE .../access/{kind}/{subject_id}. */
export function useRemoveAccess(target: AccessTarget) {
  const onSuccess = useInvalidateAccess();
  return useMutation({
    mutationFn: ({
      kind,
      subjectId,
    }: {
      kind: SubjectKind;
      subjectId: string;
    }) => accessApi.remove(target, kind, subjectId),
    onSuccess,
  });
}
