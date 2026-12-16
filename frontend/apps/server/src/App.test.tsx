import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { getSession } from '@/auth/session';
import { dummyClaims, FakeServer } from '@/test/fakeServer';
import { server } from '@/test/msw';
import { expectAddress, openApp, signInAsDummy } from '@/test/render';

describe('the shell on a dummy server', () => {
  it('sends a page without a caller to sign in, and signs in', async () => {
    const fake = new FakeServer();
    const { user } = openApp(fake, '/projects');

    await expectAddress('/login');
    expect(
      await screen.findByRole('heading', { name: 'Sign in to localhost:3000' }),
    ).toBeInTheDocument();
    // No page of the app opened, so nothing asked who the caller is.
    expect(fake.meRequests).toEqual([]);

    await signInAsDummy(user, 'alice', 'admin, devs ,admin');

    await expectAddress('/projects');
    expect(
      await screen.findByRole('heading', { name: 'Server projects' }),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole('button', {
        name: 'Account menu, signed in as alice',
      }),
    ).toBeInTheDocument();
    // The page made the unsigned token of the dummy server and sent it.
    expect(fake.meRequests.at(-1)).toMatch(/^Bearer eyJ[\w-]+\.[\w-]+\.$/);
    expect(dummyClaims(fake.meRequests.at(-1) ?? null)).toEqual({
      user: 'alice',
      groups: ['admin', 'devs'],
    });
  });

  it('shows the caller and signs out', async () => {
    const fake = new FakeServer();
    const { user } = openApp(fake, '/login');
    await signInAsDummy(user, 'alice', 'admin');

    await user.click(
      await screen.findByRole('button', {
        name: 'Account menu, signed in as alice',
      }),
    );
    const menu = await screen.findByRole('menu');
    expect(within(menu).getByText('alice')).toBeInTheDocument();
    expect(within(menu).getByText('Server admin')).toBeInTheDocument();

    await user.click(within(menu).getByRole('menuitem', { name: 'Sign out' }));

    await expectAddress('/login');
    expect(getSession()).toBeNull();
    expect(
      await screen.findByRole('heading', { name: 'Sign in to localhost:3000' }),
    ).toBeInTheDocument();
    // A user who is not an admin has no admin note.
    await signInAsDummy(user, 'bob');
    await user.click(
      await screen.findByRole('button', {
        name: 'Account menu, signed in as bob',
      }),
    );
    expect(
      within(await screen.findByRole('menu')).queryByText('Server admin'),
    ).toBeNull();
  });

  it('forgets what it read as the caller on sign-out, but not the sign-in settings', async () => {
    const fake = new FakeServer();
    const { user, queryClient } = openApp(fake, '/login');
    await signInAsDummy(user, 'alice');
    // A people search for "config" has a key whose second part is that of
    // the sign-in settings.
    queryClient.setQueryData(['subjects', 'config'], { users: [], groups: [] });

    await user.click(
      await screen.findByRole('button', { name: /Account menu/ }),
    );
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitem', {
        name: 'Sign out',
      }),
    );

    await expectAddress('/login');
    expect(queryClient.getQueryData(['subjects', 'config'])).toBeUndefined();
    expect(queryClient.getQueryData(['auth', 'config'])).toBeDefined();
  });

  it('comes back to the page it was sent from', async () => {
    const fake = new FakeServer();
    const { user } = openApp(fake, '/projects/some/deep/link?x=1');

    await expectAddress(
      `/login?returnTo=${encodeURIComponent('/projects/some/deep/link?x=1')}`,
    );
    await signInAsDummy(user, 'alice');

    await expectAddress('/projects/some/deep/link?x=1');
    expect(
      await screen.findByRole('heading', { name: 'Page not found' }),
    ).toBeInTheDocument();
    // The not-found page is inside the frame.
    expect(
      screen.getByRole('link', { name: 'Nebi server home' }),
    ).toBeInTheDocument();
  });

  it('does not go back to another origin after sign-in', async () => {
    const fake = new FakeServer();
    const { user } = openApp(fake, '/login?returnTo=//evil.example/x');
    await signInAsDummy(user, 'alice');
    await expectAddress('/projects');
  });

  it.each(['\t', '\r', '\n'])(
    'does not go back to a page with %j in it after sign-in',
    async (control) => {
      // A browser drops the character and reads //evil.example/x.
      const fake = new FakeServer();
      const { user } = openApp(
        fake,
        `/login?returnTo=${encodeURIComponent(`/${control}/evil.example/x`)}`,
      );
      await signInAsDummy(user, 'alice');
      await expectAddress('/projects');
      await screen.findByRole('button', { name: /Account menu/ });
    },
  );

  it('sends the user to sign in again on a 401, and back', async () => {
    const fake = new FakeServer();
    const { user, queryClient } = openApp(fake, '/projects/x');
    await signInAsDummy(user, 'alice');
    await expectAddress('/projects/x');
    await screen.findByRole('button', { name: /Account menu/ });

    server.use(
      http.get(`${window.location.origin}/api/v1/auth/me`, () =>
        HttpResponse.json(
          { error: { code: 'unauthorized', message: 'no', details: {} } },
          { status: 401 },
        ),
      ),
    );
    // The next request is refused: the session ended at the server.
    await queryClient.invalidateQueries({ queryKey: ['auth', 'me'] });

    await expectAddress(
      `/login?returnTo=${encodeURIComponent('/projects/x')}&reason=expired`,
    );
    expect(getSession()).toBeNull();
    expect(
      await screen.findByText('Your session ended. Sign in again to go on.'),
    ).toBeInTheDocument();

    server.use(...fake.handlers());
    await signInAsDummy(user, 'alice');
    await expectAddress('/projects/x');
  });

  it('asks for a username', async () => {
    const fake = new FakeServer();
    const { user } = openApp(fake, '/login');
    await user.click(await screen.findByRole('button', { name: 'Sign in' }));
    expect(await screen.findByText('Enter a username.')).toBeInTheDocument();
    expect(screen.getByLabelText('Username')).toHaveAttribute(
      'aria-invalid',
      'true',
    );
    expect(getSession()).toBeNull();
  });

  it('says so when the server cannot be reached', async () => {
    openApp(new FakeServer({ unreachable: true }), '/projects');
    expect(
      // The query retries twice first.
      await screen.findByRole(
        'heading',
        { name: 'Couldn’t reach the server' },
        { timeout: 9000 },
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Try again' }),
    ).toBeInTheDocument();
  }, 12_000);
});

describe('the frame', () => {
  it('has the prototype header', async () => {
    const fake = new FakeServer();
    const { user } = openApp(fake, '/login');
    await signInAsDummy(user, 'alice');
    await screen.findByRole('heading', { name: 'Server projects' });

    const banner = screen.getByRole('banner');
    const nav = within(banner).getByRole('navigation');
    const projects = within(nav).getByRole('link', { name: 'Server projects' });
    expect(projects).toHaveAttribute('aria-current', 'page');
    expect(projects).toHaveAttribute('href', '/projects');
    const docs = within(nav).getByRole('link', {
      name: /^Docs\s*\(opens in a new tab\)$/,
    });
    expect(docs).toHaveAttribute('href', 'https://github.com/nebari-dev/nebi');
    expect(docs).toHaveAttribute('target', '_blank');
    expect(within(banner).getByText('localhost:3000')).toBeInTheDocument();

    await user.click(within(banner).getByRole('button', { name: 'Theme' }));
    const items = await screen.findAllByRole('menuitemradio');
    expect(items.map((item) => item.getAttribute('aria-label'))).toEqual([
      'Light mode',
      'Dark mode',
      'System mode',
    ]);
    expect(
      screen.getByRole('menuitemradio', { name: 'System mode' }),
    ).toHaveAttribute('aria-checked', 'true');
    await user.click(screen.getByRole('menuitemradio', { name: 'Dark mode' }));
    await waitFor(() => expect(document.documentElement).toHaveClass('dark'));
    expect(window.localStorage.getItem('nebi:themeMode')).toBe('dark');
  });

  it('works under a base path', async () => {
    const fake = new FakeServer({ basePath: '/nebi' });
    const { user } = openApp(fake, '/nebi/projects');

    await expectAddress('/nebi/login');
    await signInAsDummy(user, 'alice');
    await expectAddress('/nebi/projects');
    await screen.findByRole('button', { name: /Account menu/ });
    // The API is called under the base path (the fake answers only there).
    expect(fake.meRequests.length).toBeGreaterThan(0);
    expect(
      screen.getByRole('link', { name: 'Server projects' }),
    ).toHaveAttribute('href', '/nebi/projects');
  });
});
