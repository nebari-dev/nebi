// Rendering the app in a test: the real routes in a memory router, a new
// query client, and MSW answering the client API with the handlers the
// test gives on top of defaultHandlers (no server connection, no project).
import { ThemeProvider } from '@nebi/ui/hooks/theme-provider';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http, type RequestHandler } from 'msw';
import type { ReactNode } from 'react';
import { createMemoryRouter } from 'react-router-dom';
import App from '@/App';
import type { Schemas } from '@/api/types';
import { TOURS } from '@/features/tour/tours';
import { markTourSeen, THEME_KEY } from '@/lib/preferences';
import { routes } from '@/routes';
import { server } from './msw';

/** An MSW path of the client API: api('/projects') matches /api/v1/projects. */
export const api = (path: string) => `*/api/v1${path}`;

/** The client API's refusal body. */
export function refusal(
  status: number,
  code: string,
  message = code,
  details: Record<string, unknown> = {},
) {
  return HttpResponse.json({ error: { code, message, details } }, { status });
}

export const connection: Schemas['api.ServerConnection'] = {
  url: 'https://nebi.example.org',
  auth: 'dummy',
  user_id: 'u-jordan',
  username: 'jordan.lee',
};

/** No server connection, no project, the browser's capabilities. */
export const defaultHandlers: RequestHandler[] = [
  http.get(api('/server'), () =>
    HttpResponse.json({ connection: null, linked_projects: 0 }),
  ),
  http.get(api('/projects'), () => HttpResponse.json({ projects: [] })),
  http.get(api('/capabilities'), () =>
    HttpResponse.json({
      folder_picker: false,
      save_file: false,
      allowed_origins: [],
      platform: 'linux-64',
    }),
  ),
];

export function testQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, networkMode: 'always' },
      mutations: { retry: false, networkMode: 'always' },
    },
  });
}

/**
 * Opens the app at path. Every page tour counts as seen, so no tour prompt
 * covers the page, unless the test is about the tours ({ tours: true }).
 */
export function renderApp(
  path: string,
  handlers: RequestHandler[] = [],
  options: { tours?: boolean } = {},
) {
  if (!options.tours) for (const tour of TOURS) markTourSeen(tour.id);
  server.use(...handlers, ...defaultHandlers);
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  const queryClient = testQueryClient();
  const user = userEvent.setup();
  const view = render(
    <ThemeProvider storageKey={THEME_KEY}>
      <App queryClient={queryClient} router={router} />
    </ThemeProvider>,
  );
  return { router, queryClient, user, view };
}

/** Renders a hook's host with a query client, for hook tests. */
export function withQueryClient(queryClient: QueryClient = testQueryClient()) {
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  );
}
