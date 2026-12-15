// The calls of the server import and the link details, built on the shared
// API modules and key factories (the pattern is in src/hooks/useProjects.ts).
import { useMutation, useQueryClient } from '@tanstack/react-query';
import type { ImportFromServerRequest } from '@/api/projects';
import { projectsApi } from '@/api/projects';
import { serverProjectsApi } from '@/api/serverProjects';
import { projectKeys } from '@/hooks/useProjects';
import { serverProjectKeys } from '@/hooks/useServerProjects';
import { useStartJob } from '@/hooks/useStartJob';
import type { JobMessages } from '@/store/watchedJobs';

/**
 * GET /server/projects/{id}: reads the project from the server before an
 * import, as the API advises, so a project that is gone or no longer
 * shared is reported before a local project exists. Either way the copy
 * of the list changed, so it is read again.
 */
export function useCheckServerProject() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => serverProjectsApi.get(id),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: serverProjectKeys.all }),
  });
}

/**
 * POST /projects/import-from-server, watching the server_import job with
 * the words the toast says. The new project is listed at once, in state
 * creating, so the lists are read again as soon as the call answers.
 */
export function useImportServerProject(messages: JobMessages) {
  const queryClient = useQueryClient();
  const start = useStartJob(
    (body: ImportFromServerRequest) => projectsApi.importFromServer(body),
    messages,
  );
  return {
    ...start,
    mutate: (
      body: ImportFromServerRequest,
      options?: Parameters<typeof start.mutate>[1],
    ) =>
      start.mutate(body, {
        ...options,
        onSuccess: (...args) => {
          void queryClient.invalidateQueries({ queryKey: projectKeys.all });
          void queryClient.invalidateQueries({
            queryKey: serverProjectKeys.all,
          });
          options?.onSuccess?.(...args);
        },
      }),
  };
}
