// Publications. The pattern is described in useProjects.ts. Publish and
// unpublish are in src/features/publish/hooks.ts.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { publicationsApi } from '@/api/publications';
import { versionKeys } from './useVersions';

export const publicationKeys = {
  all: ['publications'] as const,
  project: (projectId: string) => [...publicationKeys.all, projectId] as const,
  defaults: (projectId: string, ref: string) =>
    [...publicationKeys.all, projectId, 'defaults', ref] as const,
};

/** GET /projects/{id}/versions/{ref}/publish-defaults. */
export function usePublishDefaults(projectId: string, ref: string) {
  return useQuery({
    queryKey: publicationKeys.defaults(projectId, ref),
    queryFn: ({ signal }) => publicationsApi.defaults(projectId, ref, signal),
  });
}

/** DELETE /publications/{id}. */
export function useForgetPublication(projectId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => publicationsApi.forget(id),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: publicationKeys.project(projectId),
        }),
        queryClient.invalidateQueries({
          queryKey: versionKeys.project(projectId),
        }),
      ]),
  });
}
