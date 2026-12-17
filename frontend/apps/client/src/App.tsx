import { type QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import {
  createBrowserRouter,
  type DataRouter,
  RouterProvider,
} from 'react-router-dom';
import { onSessionEnded } from '@/api/http';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { HostBridge } from '@/features/embedding/HostBridge';
import { AppRouterContext } from '@/hooks/useCurrentPathname';
import { basePath } from '@/lib/basePath';
import { createQueryClient } from '@/lib/queryClient';
import { SessionOver } from '@/pages/session-over';
import { routes } from '@/routes';
import { useSession } from '@/store/session';

// A 401 from the API ends the session for the whole page.
onSessionEnded(() => useSession.getState().end());

interface AppProps {
  queryClient?: QueryClient;
  /** A router of the tests (createMemoryRouter(routes)); the browser's otherwise. */
  router?: DataRouter;
}

export default function App({ queryClient, router }: AppProps) {
  const [client] = useState(() => queryClient ?? createQueryClient());
  const [appRouter] = useState(
    () =>
      router ?? createBrowserRouter(routes, { basename: basePath() || '/' }),
  );
  const over = useSession((s) => s.over);
  if (over) return <SessionOver />;
  return (
    <ErrorBoundary>
      <QueryClientProvider client={client}>
        <HostBridge />
        <AppRouterContext value={appRouter}>
          <RouterProvider router={appRouter} />
        </AppRouterContext>
      </QueryClientProvider>
    </ErrorBoundary>
  );
}
