// Publications. The pattern is described in useProjects.ts.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { PublishRequest } from '@/api/publications';
import { publicationsApi } from '@/api/publications';
import { useStartJob } from './useStartJob';
import { versionKeys } from './useVersions';

export const publicationKeys = {
  all: ['publications'] as const,
  project: (projectId: string) => [...publicationKeys.all, projectId] as const,
  defaults: (projectId: string, ref: string) =>
    [...publicationKeys.all, projectId, 'defaults', ref] as const,
};

/** GET /projects/{id}/publications. */
export function usePublications(projectId: string) {
  return useQuery({
    queryKey: publicationKeys.project(projectId),
    queryFn: ({ signal }) => publicationsApi.list(projectId, signal),
  });
}

/** GET /projects/{id}/versions/{ref}/publish-defaults. */
export function usePublishDefaults(projectId: string, ref: string) {
  return useQuery({
    queryKey: publicationKeys.defaults(projectId, ref),
    queryFn: ({ signal }) => publicationsApi.defaults(projectId, ref, signal),
  });
}

/** POST /projects/{id}/versions/{ref}/publish, watching the job. */
export function usePublish(projectId: string) {
  return useStartJob(({ ref, ...body }: PublishRequest & { ref: string }) =>
    publicationsApi.publish(projectId, ref, body),
  );
}

/** POST /publications/{id}/unpublish, watching the job. */
export function useUnpublish() {
  return useStartJob((id: string) => publicationsApi.unpublish(id));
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
