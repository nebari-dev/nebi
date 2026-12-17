// The pattern every resource's file in src/hooks follows (this file is the
// example):
//
// 1. A query-key factory, projectKeys, so every key of the resource is
//    built in one place: projectKeys.all is the prefix that invalidates
//    them all, projectKeys.detail(id) one project. The hooks of features/
//    and pages/ build their keys with these factories too.
// 2. Read hooks shared by several screens: useQuery with the factory's
//    key and the src/api function. They poll with pollEvery() or
//    pollFasterWhile() from src/lib/polling.ts, never a number of their
//    own. A component reads data, isPending (first load), isError and
//    error, and shows them with <QueryState> (src/components/QueryState).
// 3. A write lives with the feature or page that makes it (its hooks.ts),
//    as a useMutation around one src/api function that invalidates the
//    keys it changes on success. A write that starts a job goes through
//    useStartJob (src/hooks/useStartJob.ts) instead, which watches the job
//    and invalidates by the job's type when it ends.
//
// TanStack Query holds all server data; no store copies it.

import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import type { ProjectDetailResponse, ProjectList } from '@/api/projects';
import { projectsApi } from '@/api/projects';
import { pollEvery, pollFasterWhile } from '@/lib/polling';

export const projectKeys = {
  all: ['projects'] as const,
  list: () => [...projectKeys.all, 'list'] as const,
  detail: (id: string) => [...projectKeys.all, 'detail', id] as const,
  serverLinks: (id: string) =>
    [...projectKeys.all, 'server-links', id] as const,
  workingCopy: (id: string) =>
    [...projectKeys.all, 'working-copy', id] as const,
  defaultPath: (name: string) =>
    [...projectKeys.all, 'default-path', name] as const,
  validateName: (name: string, excludeId?: string) =>
    [...projectKeys.all, 'validate-name', name, excludeId ?? null] as const,
};

const busy = (state: string | undefined) =>
  state === 'creating' || state === 'installing' || state === 'uninstalling';

/** GET /projects, polled, faster while a project has a job. */
export function useProjects() {
  return useQuery({
    queryKey: projectKeys.list(),
    queryFn: ({ signal }) => projectsApi.list(signal),
    refetchInterval: pollFasterWhile<ProjectList>(
      (data) => data?.projects?.some((p) => busy(p.state)) ?? false,
    ),
  });
}

/** GET /projects/{id}, polled, faster while it has a job. */
export function useProject(id: string) {
  return useQuery({
    queryKey: projectKeys.detail(id),
    queryFn: ({ signal }) => projectsApi.get(id, signal),
    refetchInterval: pollFasterWhile<ProjectDetailResponse>((data) =>
      busy(data?.state),
    ),
  });
}

/** A project as the projects list last had it, while its page loads. */
export function useListedProject(id: string) {
  return useQueryClient()
    .getQueryData<ProjectList>(projectKeys.list())
    ?.projects?.find((p) => p.id === id);
}

/** GET /projects/{id}/server-links. */
export function useServerLinks(id: string) {
  return useQuery({
    queryKey: projectKeys.serverLinks(id),
    queryFn: ({ signal }) => projectsApi.serverLinks(id, signal),
    refetchInterval: pollEvery('idle'),
  });
}

/** GET /projects/{id}/working-copy, polled while on screen. */
export function useWorkingCopy(id: string, enabled = true) {
  return useQuery({
    queryKey: projectKeys.workingCopy(id),
    queryFn: ({ signal }) => projectsApi.workingCopy(id, signal),
    refetchInterval: pollEvery('idle'),
    enabled,
  });
}

/** GET /projects/default-path for a name. */
export function useDefaultPath(name: string) {
  return useQuery({
    queryKey: projectKeys.defaultPath(name),
    queryFn: ({ signal }) => projectsApi.defaultPath(name, signal),
    enabled: name.trim() !== '',
    placeholderData: keepPreviousData,
  });
}

/** GET /projects/validate-name: an invalid or taken name is an error. */
export function useValidateName(name: string, excludeId?: string) {
  return useQuery({
    queryKey: projectKeys.validateName(name, excludeId),
    queryFn: ({ signal }) =>
      projectsApi.validateName({ name, exclude_id: excludeId }, signal),
    enabled: name.trim() !== '',
    retry: false,
  });
}

/** DELETE /projects/{id}/server-links/{link_id}. */
export function useRemoveServerLink(id: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (linkId: string) => projectsApi.removeServerLink(id, linkId),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: projectKeys.all }),
  });
}
