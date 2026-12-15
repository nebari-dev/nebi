// The server's projects. The pattern is described in useProjects.ts.

import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { serverProjectsApi } from '@/api/serverProjects';
import { pollEvery } from '@/lib/polling';

export const serverProjectKeys = {
  all: ['server-projects'] as const,
  list: (search = '') => [...serverProjectKeys.all, 'list', search] as const,
  detail: (id: string) => [...serverProjectKeys.all, 'detail', id] as const,
};

/** GET /server/projects, searched; keeps the last list while typing. */
export function useServerProjects(search = '', enabled = true) {
  return useQuery({
    queryKey: serverProjectKeys.list(search),
    queryFn: ({ signal }) => serverProjectsApi.list(search, signal),
    refetchInterval: pollEvery('server'),
    placeholderData: keepPreviousData,
    enabled,
  });
}

/** GET /server/projects/{id}. */
export function useServerProject(id: string) {
  return useQuery({
    queryKey: serverProjectKeys.detail(id),
    queryFn: ({ signal }) => serverProjectsApi.get(id, signal),
  });
}

/** POST /server/projects/refresh. */
export function useRefreshServerProjects() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: () => serverProjectsApi.refresh(),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: serverProjectKeys.all }),
  });
}
