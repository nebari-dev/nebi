// The pattern every resource's hooks follow (this file is the example):
//
// 1. A query-key factory, projectKeys, so every key of the resource is
//    built in one place: projectKeys.all is the prefix that invalidates
//    them all, projectKeys.detail(id) one project.
// 2. Read hooks, one per read a page needs: useQuery with the factory's
//    key and the src/api function. They poll with pollEvery() or
//    pollFasterWhile() from src/lib/polling.ts, never a number of their
//    own. A component reads data, isPending (first load), isError and
//    error, and shows them with <QueryState> (src/components/QueryState).
// 3. Plain write hooks: useMutation around one src/api function that
//    invalidates the keys it changes on success. A write that starts a job
//    goes through useStartJob (src/hooks/useStartJob.ts) instead, which
//    watches the job and invalidates by the job's type when it ends.
//
// TanStack Query holds all server data; no store copies it.

import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import type {
  CreateProjectRequest,
  ImportFromRegistryRequest,
  ImportFromServerRequest,
  InstallRequest,
  ProjectDetailResponse,
  ProjectList,
  RecordWorkingCopyRequest,
  RenameProjectRequest,
} from '@/api/projects';
import { projectsApi } from '@/api/projects';
import { pollEvery, pollFasterWhile } from '@/lib/polling';
import { useStartJob } from './useStartJob';
import { versionKeys } from './useVersions';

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

/** POST /projects: creates a project and watches its create job. */
export function useCreateProject() {
  return useStartJob((body: CreateProjectRequest) => projectsApi.create(body));
}

/** POST /projects/import-from-registry, watching the job. */
export function useImportFromRegistry() {
  return useStartJob((body: ImportFromRegistryRequest) =>
    projectsApi.importFromRegistry(body),
  );
}

/** POST /projects/import-from-server, watching the job. */
export function useImportFromServer() {
  return useStartJob((body: ImportFromServerRequest) =>
    projectsApi.importFromServer(body),
  );
}

/** POST /projects/{id}/install, watching the job. */
export function useInstall(id: string) {
  return useStartJob((body: InstallRequest = {}) =>
    projectsApi.install(id, body),
  );
}

/** POST /projects/{id}/uninstall, watching the job. */
export function useUninstall(id: string) {
  return useStartJob(() => projectsApi.uninstall(id));
}

/**
 * DELETE /projects/{id}: with deleteFiles a delete_files job, watched;
 * without, the records go at once.
 */
export function useDeleteProject(id: string) {
  const queryClient = useQueryClient();
  return useStartJob(async (deleteFiles: boolean) => {
    const answer = await projectsApi.remove(id, deleteFiles);
    if (!answer) {
      await queryClient.invalidateQueries({ queryKey: projectKeys.all });
    }
    return answer;
  });
}

/** PATCH /projects/{id}. */
export function useRenameProject(id: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: RenameProjectRequest) => projectsApi.rename(id, body),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: projectKeys.all }),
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

/** POST /projects/{id}/working-copy/record. */
export function useRecordWorkingCopy(id: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: RecordWorkingCopyRequest) =>
      projectsApi.recordWorkingCopy(id, body),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: projectKeys.all }),
        queryClient.invalidateQueries({ queryKey: versionKeys.project(id) }),
      ]),
  });
}
