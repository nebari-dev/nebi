import { QueryClient } from '@tanstack/react-query';
import { isApiError } from '@/api/errors';

/**
 * The app's query client. networkMode is 'always' in the browser and in the
 * desktop window: the client API is on this machine, so the OS saying it
 * is offline must not pause a query or a mutation. A refusal (4xx) is not
 * retried; other failures are tried twice more. Focus does not refetch:
 * the pages poll (src/lib/polling.ts).
 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        networkMode: 'always',
        refetchOnWindowFocus: false,
        retry: (failureCount, error) =>
          failureCount < 2 &&
          !(isApiError(error) && error.status >= 400 && error.status < 500),
      },
      mutations: {
        networkMode: 'always',
        retry: false,
      },
    },
  });
}
