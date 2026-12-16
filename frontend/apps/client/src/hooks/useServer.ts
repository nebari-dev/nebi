// The server connection. The pattern is described in useProjects.ts.
// Connecting and following a sign-in are in src/pages/server/hooks.ts.
// Whether server actions are available, and why not, is
// useServerActions.ts, built on useServerStatus.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { serverApi } from '@/api/server';
import { pollEvery } from '@/lib/polling';

export const serverKeys = {
  all: ['server'] as const,
  status: () => [...serverKeys.all, 'status'] as const,
  signIn: (id: string) => [...serverKeys.all, 'sign-in', id] as const,
};

/**
 * GET /server, polled. A connection with unreachable_since or
 * auth_expired is still stored: see useServerActions for what it allows.
 */
export function useServerStatus() {
  return useQuery({
    queryKey: serverKeys.status(),
    queryFn: ({ signal }) => serverApi.status(signal),
    refetchInterval: pollEvery('idle'),
  });
}

/**
 * The signed-in user's ID on the server (GET /server's user_id), or
 * undefined when there is no connection. "You" is matched by it, never by
 * a username.
 */
export function useMyServerUserId(): string | undefined {
  const status = useServerStatus();
  return status.data?.connection?.user_id || undefined;
}

function useInvalidateEverything() {
  const queryClient = useQueryClient();
  // A connection change changes every project's sync state and links.
  return () => queryClient.invalidateQueries();
}

/** POST /server/probe. */
export function useProbeServer() {
  return useMutation({ mutationFn: (url: string) => serverApi.probe(url) });
}

/** POST /server/verify. */
export function useVerifyServer() {
  const onSuccess = useInvalidateEverything();
  return useMutation({ mutationFn: () => serverApi.verify(), onSuccess });
}

/** DELETE /server. */
export function useDisconnectServer() {
  const onSuccess = useInvalidateEverything();
  return useMutation({ mutationFn: () => serverApi.disconnect(), onSuccess });
}

/** POST /server/sign-ins. */
export function useStartSignIn() {
  return useMutation({
    mutationFn: (url: string) => serverApi.startSignIn(url),
  });
}

/** DELETE /server/sign-ins/{id}. */
export function useCancelSignIn() {
  return useMutation({
    mutationFn: (id: string) => serverApi.cancelSignIn(id),
  });
}
