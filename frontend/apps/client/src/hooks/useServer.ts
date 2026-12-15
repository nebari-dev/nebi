// The server connection. The pattern is described in useProjects.ts.
// Whether server actions are available, and why not, is
// useServerActions.ts, built on useServerStatus.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { ConnectServerRequest } from '@/api/server';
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

/** GET /server/sign-ins/{id}, polled until it is no longer pending. */
export function useSignIn(id: string | undefined) {
  return useQuery({
    queryKey: serverKeys.signIn(id ?? ''),
    queryFn: ({ signal }) => serverApi.signIn(id as string, false, signal),
    enabled: !!id,
    refetchInterval: (query) =>
      query.state.data?.status === 'pending' || !query.state.data
        ? pollEvery('jobRunning')
        : false,
  });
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

/** POST /server/connect, with a token or a dummy user name. */
export function useConnectServer() {
  const onSuccess = useInvalidateEverything();
  return useMutation({
    mutationFn: (body: ConnectServerRequest) => serverApi.connect(body),
    onSuccess,
  });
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
