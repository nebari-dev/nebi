// The Server page's calls beyond the shared hooks, built on the shared API
// modules and key factories (the pattern is in src/hooks/useProjects.ts).
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { serverApi } from '@/api/server';
import { serverKeys } from '@/hooks/useServer';
import { pollEvery } from '@/lib/polling';

/**
 * GET /server/sign-ins/{id}, polled while it is pending. A refused or
 * expired sign-in is an error (sign_in_denied, sign_in_expired): it is
 * not retried, and the polling stops.
 */
export function useSignInStatus(id: string | undefined) {
  return useQuery({
    queryKey: serverKeys.signIn(id ?? ''),
    queryFn: ({ signal }) => serverApi.signIn(id as string, false, signal),
    enabled: !!id,
    retry: false,
    refetchInterval: (query) =>
      query.state.status !== 'error' &&
      (query.state.data?.status ?? 'pending') === 'pending'
        ? pollEvery('jobRunning')
        : false,
  });
}

/**
 * POST /server/connect with a pasted token. The token is read from
 * token() when the call runs and is not a variable of the mutation, so
 * the query client never holds it (assumption 14 of
 * https://github.com/nebari-dev/nebi/issues/740): it is sent once and
 * kept nowhere.
 */
export function useConnectWithToken(token: () => string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (url: string) => serverApi.connect({ url, token: token() }),
    // A new connection changes every project's sync state and links.
    onSuccess: () => queryClient.invalidateQueries(),
  });
}
