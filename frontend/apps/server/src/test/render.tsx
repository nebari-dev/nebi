import { ThemeProvider } from '@nebi/ui/hooks/theme-provider';
import { THEME_STORAGE_KEY } from '@nebi/ui/lib/theme';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, vi } from 'vitest';
import App from '@/App';
import { browser } from '@/auth/browser';
import { makeQueryClient } from '@/lib/queryClient';
import type { FakeServer } from './fakeServer';
import { server } from './msw';

/**
 * Loads the app at path, as a new page would: a new query client and no
 * session, with the fake server answering. Returns the URLs the page sent
 * the browser to (the identity provider's pages).
 */
export function openApp(fake: FakeServer, path: string) {
  server.use(...fake.handlers());
  window.__NEBI_BASE_PATH__ = fake.options.basePath;
  window.history.replaceState(null, '', path);
  const left: string[] = [];
  vi.spyOn(browser, 'assign').mockImplementation((url) => {
    left.push(url);
  });
  const user = userEvent.setup();
  const queryClient = makeQueryClient();
  const view = render(
    <ThemeProvider storageKey={THEME_STORAGE_KEY}>
      <App queryClient={queryClient} />
    </ThemeProvider>,
  );
  return { user, left, view, queryClient };
}

/** The page's path and query, as the address bar shows them. */
export function address(): string {
  return `${window.location.pathname}${window.location.search}`;
}

/** Waits for the address bar to show path. */
export async function expectAddress(path: string) {
  await waitFor(() => expect(address()).toBe(path));
}

/** Signs in on the dummy sign-in screen. */
export async function signInAsDummy(
  user: ReturnType<typeof userEvent.setup>,
  username: string,
  groups = '',
) {
  await user.type(await screen.findByLabelText('Username'), username);
  if (groups) await user.type(screen.getByLabelText('Groups'), groups);
  await user.click(screen.getByRole('button', { name: 'Sign in' }));
}
