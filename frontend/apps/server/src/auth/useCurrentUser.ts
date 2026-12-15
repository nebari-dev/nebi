import { useQuery } from '@tanstack/react-query';
import { authApi } from '@/api/auth';
import { useAuth } from './context';

/** The caller, from GET /auth/me. */
export function useCurrentUser() {
  const { session } = useAuth();
  return useQuery({
    queryKey: ['auth', 'me'],
    queryFn: ({ signal }) => authApi.me(signal),
    enabled: session !== null,
    staleTime: 60_000,
  });
}
