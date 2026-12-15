// A project's sync with the server. The pattern is described in
// useProjects.ts. The jobs these start are invalidated by the table in
// src/lib/jobs.ts.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type {
  PullRequest,
  PushRequest,
  ResetToServerRequest,
} from '@/api/sync';
import { syncApi } from '@/api/sync';
import { pollEvery } from '@/lib/polling';
import { useStartJob } from './useStartJob';

export const syncKeys = {
  all: ['sync'] as const,
  project: (projectId: string) => [...syncKeys.all, projectId] as const,
};

/** GET /projects/{id}/sync. */
export function useProjectSync(projectId: string, enabled = true) {
  return useQuery({
    queryKey: syncKeys.project(projectId),
    queryFn: ({ signal }) => syncApi.get(projectId, signal),
    refetchInterval: pollEvery('idle'),
    enabled,
  });
}

/** POST /projects/{id}/sync/refresh. */
export function useRefreshSync(projectId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => syncApi.refresh(projectId),
    onSuccess: (sync) => {
      queryClient.setQueryData(syncKeys.project(projectId), sync);
    },
  });
}

/** POST /projects/{id}/push/check. */
export function useCheckPush(projectId: string) {
  return useMutation({
    mutationFn: (body: PushRequest) => syncApi.checkPush(projectId, body),
  });
}

/** POST /projects/{id}/push, watching the job. */
export function usePush(projectId: string) {
  return useStartJob((body: PushRequest) => syncApi.push(projectId, body));
}

/** POST /projects/{id}/pull, watching the job. */
export function usePull(projectId: string) {
  return useStartJob((body: PullRequest = {}) => syncApi.pull(projectId, body));
}

/** POST /projects/{id}/rebase, watching the job. */
export function useRebase(projectId: string) {
  return useStartJob(() => syncApi.rebase(projectId));
}

/** POST /projects/{id}/reset-to-server, watching the job. */
export function useResetToServer(projectId: string) {
  return useStartJob((body: ResetToServerRequest) =>
    syncApi.resetToServer(projectId, body),
  );
}
