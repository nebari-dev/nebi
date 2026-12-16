// Rendering one piece of this part in a test, as it renders in a page:
// inside the frame (the toasts of watched jobs, the toaster, tooltips),
// with the app's providers, a memory router and MSW. The pieces placed in
// other parts' slots are tested this way until they are placed.
import { ThemeProvider } from '@nebi/ui/hooks/theme-provider';
import { render } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { RequestHandler } from 'msw';
import type { ReactNode } from 'react';
import { createMemoryRouter } from 'react-router-dom';
import App from '@/App';
import { AppFrame } from '@/components/layout/AppFrame';
import { THEME_KEY } from '@/lib/preferences';
import { server } from '@/test/msw';
import { defaultHandlers, testQueryClient } from '@/test/render';

export function renderPiece(piece: ReactNode, handlers: RequestHandler[] = []) {
  server.use(...handlers, ...defaultHandlers);
  const router = createMemoryRouter(
    [
      { path: '/registries', element: <AppFrame>Registries page</AppFrame> },
      { path: '*', element: <AppFrame>{piece}</AppFrame> },
    ],
    { initialEntries: ['/projects/p-1'] },
  );
  const queryClient = testQueryClient();
  const user = userEvent.setup();
  const view = render(
    <ThemeProvider storageKey={THEME_KEY}>
      <App queryClient={queryClient} router={router} />
    </ThemeProvider>,
  );
  return { router, queryClient, user, view };
}
