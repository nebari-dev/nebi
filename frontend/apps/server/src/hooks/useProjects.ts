import {
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { isApiError } from '@/api/errors';
import { type Project, projectsApi } from '@/api/projects';

export const projectKeys = {
  /** Every project the caller can view, all pages of GET /projects. */
  all: ['projects', 'all'] as const,
};

/**
 * Every project the caller can view. A refetch keeps the rows it had until
 * the new list arrives.
 */
export function useAllProjects() {
  return useQuery({
    queryKey: projectKeys.all,
    queryFn: ({ signal }) => projectsApi.listAll(signal),
  });
}

/**
 * Takes the project out of the cached list at once, and fetches the list
 * again. For a project that was deleted, or that the caller can no longer
 * see: the share dialog (part 6 of
 * https://github.com/nebari-dev/nebi/issues/742) calls it on `not_found`
 * and `forbidden` too.
 */
export function dropProject(queryClient: QueryClient, id: string): void {
  queryClient.setQueryData<Project[]>(projectKeys.all, (projects) =>
    projects?.filter((p) => p.id !== id),
  );
  void queryClient.invalidateQueries({ queryKey: projectKeys.all });
}

/**
 * Deletes a project from the server. On success, and on `not_found` (it is
 * gone already), its row leaves the list.
 */
export function useDeleteProject() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (project: Project) => projectsApi.remove(project.id),
    onSuccess: (_data, project) => dropProject(queryClient, project.id),
    onError: (error, project) => {
      if (isApiError(error) && error.code === 'not_found') {
        dropProject(queryClient, project.id);
      } else if (isApiError(error) && error.code === 'forbidden') {
        // The caller's role changed under the list: read it again.
        void queryClient.invalidateQueries({ queryKey: projectKeys.all });
      }
    },
  });
}
