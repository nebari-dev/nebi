import { QueryClient } from '@tanstack/react-query';
import { isApiError } from '@/api/errors';

/**
 * The API's data. The server is a real network hop, so queries and
 * mutations pause while the browser is offline (networkMode 'online'). A
 * refusal (4xx) is an answer and is not retried.
 */
export function makeQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        refetchOnWindowFocus: false,
        networkMode: 'online',
        retry: (failures, error) =>
          failures < 2 &&
          !(isApiError(error) && error.status >= 400 && error.status < 500),
      },
      mutations: { networkMode: 'online', retry: false },
    },
  });
}

export const queryClient = makeQueryClient();
