// The server's projects. The pattern is described in useProjects.ts.

import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import {
  type ServerProjectList,
  type ServerProjectListQuery,
  type ServerProjectSort,
  serverProjectsApi,
} from '@/api/serverProjects';
import { pollEvery } from '@/lib/polling';

/** How many projects a page of GET /server/projects asks for. */
const SERVER_PROJECTS_PAGE_SIZE = 50;

/** The most projects a page of GET /server/projects may hold. */
const SERVER_PROJECTS_MAX_LIMIT = 500;

export const serverProjectKeys = {
  all: ['server-projects'] as const,
  list: (query: ServerProjectListQuery) =>
    [...serverProjectKeys.all, 'list', query] as const,
  pages: (query: ServerProjectPagesQuery) =>
    [...serverProjectKeys.all, 'pages', query] as const,
};

export interface ServerProjectPagesQuery {
  search: string;
  sort: ServerProjectSort;
}

/**
 * GET /server/projects one page at a time, as the Jobs page reads GET
 * /jobs: searched and sorted by the API, the next page read with the last
 * page's next_cursor, and a poll reading every loaded page again in order.
 * Keeps the last pages while the search or the sort changes.
 */
export function useServerProjectPages(
  query: ServerProjectPagesQuery,
  enabled = true,
) {
  return useInfiniteQuery({
    queryKey: serverProjectKeys.pages(query),
    queryFn: ({ pageParam, signal }) =>
      serverProjectsApi.list(
        {
          ...query,
          limit: SERVER_PROJECTS_PAGE_SIZE,
          ...(pageParam ? { cursor: pageParam } : {}),
        },
        signal,
      ),
    initialPageParam: '',
    getNextPageParam: (page: ServerProjectList) =>
      page.next_cursor || undefined,
    refetchInterval: pollEvery('server'),
    placeholderData: keepPreviousData,
    enabled,
  });
}

/**
 * The server projects this machine knows of, to tell a taken name before
 * a first push: one page of the largest size. A name beyond it is still
 * refused by the server (server_name_taken).
 */
export function useKnownServerProjects(enabled = true) {
  const query = { limit: SERVER_PROJECTS_MAX_LIMIT };
  return useQuery({
    queryKey: serverProjectKeys.list(query),
    queryFn: ({ signal }) => serverProjectsApi.list(query, signal),
    enabled,
  });
}

/** Every project of the server project lists in the cache, to look one up. */
export function cachedServerProjects(
  data: ServerProjectList | { pages: ServerProjectList[] } | undefined,
): NonNullable<ServerProjectList['projects']> {
  if (!data) return [];
  const pages = 'pages' in data ? data.pages : [data];
  return pages.flatMap((page) => page.projects ?? []);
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
