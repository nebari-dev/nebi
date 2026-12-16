import { cleanup, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { getSession, setSession } from '@/auth/session';
import { CLIENT_ID, FakeProvider, ISSUER } from '@/test/fakeProvider';
import { FakeServer } from '@/test/fakeServer';
import { expectAddress, openApp } from '@/test/render';
import { tokenWrites, writes } from '@/test/storage';
import { PENDING_SIGNIN_PREFIX } from './oidc';

function pendingSignIns(): string[] {
  const keys: string[] = [];
  for (let i = 0; i < sessionStorage.length; i++) {
    const key = sessionStorage.key(i);
    if (key?.startsWith(PENDING_SIGNIN_PREFIX)) keys.push(key);
  }
  return keys;
}

/** A new page load: the tab's memory is gone, its sessionStorage is not. */
function reload() {
  cleanup();
  setSession(null);
}

async function waitForLeave(left: string[], count = 1) {
  await expect.poll(() => left.length, { timeout: 5000 }).toBe(count);
  return left[count - 1];
}

/**
 * Opens path with no session, follows the page to the provider, signs in
 * there and loads the callback. Returns the provider's URL.
 */
async function signIn(fake: FakeServer, provider: FakeProvider, path: string) {
  const first = openApp(fake, path);
  const authorizeUrl = await waitForLeave(first.left);
  const callback = new URL(provider.authorize(authorizeUrl));
  reload();
  const second = openApp(fake, `${callback.pathname}${callback.search}`);
  return { authorizeUrl, ...second };
}

describe('sign-in on an oidc server', () => {
  it('goes to the provider with PKCE and comes back to the page', async () => {
    const provider = new FakeProvider();
    const fake = new FakeServer({ provider });
    const { left } = openApp(fake, '/projects/deep?x=1');

    const authorizeUrl = new URL(await waitForLeave(left));
    expect(`${authorizeUrl.origin}${authorizeUrl.pathname}`).toBe(
      `${ISSUER}/protocol/openid-connect/auth`,
    );
    const params = authorizeUrl.searchParams;
    expect(params.get('client_id')).toBe(CLIENT_ID);
    expect(params.get('response_type')).toBe('code');
    expect(params.get('code_challenge_method')).toBe('S256');
    expect(params.get('code_challenge')).toMatch(/^[\w-]{43}$/);
    expect(params.get('redirect_uri')).toBe(
      'http://localhost:3000/auth/callback',
    );
    expect(params.get('scope')).toBe('openid profile email');
    // The sign-in in progress, and nothing else, is in sessionStorage.
    expect(pendingSignIns()).toHaveLength(1);
    const pending = sessionStorage.getItem(pendingSignIns()[0]) ?? '';
    expect(JSON.parse(pending)).toMatchObject({
      code_verifier: expect.any(String),
      data: { returnTo: '/projects/deep?x=1' },
    });

    const callback = new URL(provider.authorize(authorizeUrl.toString()));
    reload();
    openApp(fake, `${callback.pathname}${callback.search}`);

    await expectAddress('/projects/deep?x=1');
    expect(
      await screen.findByRole('button', {
        name: 'Account menu, signed in as priya.shah',
      }),
    ).toBeInTheDocument();
    // The code was swapped for tokens with the verifier...
    const exchange = provider.tokenRequests[0];
    expect(exchange.get('grant_type')).toBe('authorization_code');
    expect(exchange.get('code_verifier')).toBeTruthy();
    // ...the access token is sent as a bearer token...
    expect(fake.meRequests.at(-1)).toBe(`Bearer ${getSession()?.accessToken}`);
    expect(getSession()?.kind).toBe('oidc');
    // ...and the sign-in in progress is gone.
    expect(pendingSignIns()).toEqual([]);
    expect(sessionStorage.length).toBe(0);
    expect(tokenWrites(provider.issued)).toEqual([]);
  });

  it('works under a base path', async () => {
    const provider = new FakeProvider();
    const fake = new FakeServer({ provider, basePath: '/nebi' });
    const { authorizeUrl } = await signIn(fake, provider, '/nebi/projects');
    expect(new URL(authorizeUrl).searchParams.get('redirect_uri')).toBe(
      'http://localhost:3000/nebi/auth/callback',
    );
    await expectAddress('/nebi/projects');
    await screen.findByRole('button', { name: /Account menu/ });
  });

  it('refuses a callback it did not start, and forgets every sign-in in progress', async () => {
    const provider = new FakeProvider();
    const fake = new FakeServer({ provider });
    const { left } = openApp(fake, '/projects');
    const authorizeUrl = await waitForLeave(left);
    const callback = new URL(provider.authorize(authorizeUrl));
    callback.searchParams.set('state', 'forged');
    reload();
    const second = openApp(fake, `${callback.pathname}${callback.search}`);

    await expectAddress('/login?reason=failed');
    expect(
      await screen.findByText('Sign-in did not finish. Try again.'),
    ).toBeInTheDocument();
    expect(getSession()).toBeNull();
    expect(pendingSignIns()).toEqual([]);
    // The sign-in screen does not send the user back on its own.
    expect(second.left).toEqual([]);
  });

  it('renews the access token with the refresh token on a 401', async () => {
    const provider = new FakeProvider();
    const fake = new FakeServer({ provider });
    const { queryClient } = await signIn(fake, provider, '/projects');
    await screen.findByRole('button', { name: /Account menu/ });
    const first = getSession()?.accessToken;

    provider.expireAccessTokens();
    await queryClient.invalidateQueries({ queryKey: ['auth', 'me'] });

    await expect
      .poll(() => provider.tokenRequests.at(-1)?.get('grant_type'))
      .toBe('refresh_token');
    await expect
      .poll(() => fake.meRequests.at(-1))
      .toBe(`Bearer ${getSession()?.accessToken}`);
    expect(getSession()?.accessToken).not.toBe(first);
    expect(fake.meRequests.at(-2)).toBe(`Bearer ${first}`);
    await expectAddress('/projects');
    expect(tokenWrites(provider.issued)).toEqual([]);
  });

  it('sends the user to the sign-in screen when the token cannot be renewed', async () => {
    const provider = new FakeProvider({ refuseRefresh: true });
    const fake = new FakeServer({ provider });
    const { queryClient, left, user } = await signIn(
      fake,
      provider,
      '/projects/x',
    );
    await screen.findByRole('button', { name: /Account menu/ });

    provider.expireAccessTokens();
    await queryClient.invalidateQueries({ queryKey: ['auth', 'me'] });

    await expectAddress(
      `/login?returnTo=${encodeURIComponent('/projects/x')}&reason=expired`,
    );
    expect(getSession()).toBeNull();
    // Not straight back to the provider: the user chooses to sign in.
    expect(left).toEqual([]);
    await user.click(await screen.findByRole('button', { name: 'Sign in' }));
    const again = new URL(await waitForLeave(left));
    expect(again.origin).toBe(new URL(ISSUER).origin);
  });

  it('signs out at the provider when it has an end-session endpoint', async () => {
    const provider = new FakeProvider();
    const fake = new FakeServer({ provider });
    const { left, user } = await signIn(fake, provider, '/projects');
    await user.click(
      await screen.findByRole('button', { name: /Account menu/ }),
    );
    const idToken = getSession()?.idToken;
    expect(idToken).toBeTruthy();
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitem', {
        name: 'Sign out',
      }),
    );

    const endSession = new URL(await waitForLeave(left));
    expect(`${endSession.origin}${endSession.pathname}`).toBe(
      `${ISSUER}/protocol/openid-connect/logout`,
    );
    expect(endSession.searchParams.get('id_token_hint')).toBe(idToken);
    expect(endSession.searchParams.get('post_logout_redirect_uri')).toBe(
      'http://localhost:3000/login',
    );
    expect(getSession()).toBeNull();
    // Signing out keeps no state anywhere.
    expect(sessionStorage.length).toBe(0);
  });

  it('signs out of the page only when the provider has no end-session endpoint', async () => {
    const provider = new FakeProvider({ endSession: false });
    const fake = new FakeServer({ provider });
    const { left, user } = await signIn(fake, provider, '/projects');

    await user.click(
      await screen.findByRole('button', { name: /Account menu/ }),
    );
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitem', {
        name: 'Sign out',
      }),
    );

    await expectAddress('/login');
    expect(getSession()).toBeNull();
    expect(left).toEqual([]);
    expect(
      await screen.findByRole('button', { name: 'Sign in' }),
    ).toBeInTheDocument();
  });

  it('never writes a token to web storage or a cookie', async () => {
    const provider = new FakeProvider();
    const fake = new FakeServer({ provider });
    const { queryClient } = await signIn(fake, provider, '/projects');
    await screen.findByRole('button', { name: /Account menu/ });
    provider.expireAccessTokens();
    await queryClient.invalidateQueries({ queryKey: ['auth', 'me'] });
    await expect.poll(() => provider.issued.length).toBeGreaterThan(3);

    expect(provider.issued.length).toBeGreaterThan(0);
    expect(tokenWrites(provider.issued)).toEqual([]);
    // The only writes: the theme, and the sign-in in progress.
    for (const write of writes) {
      if (write.area === 'localStorage') {
        expect(write.key).toBe('nebi:themeMode');
      } else {
        expect(write.area).toBe('sessionStorage');
        expect(write.key.startsWith(PENDING_SIGNIN_PREFIX)).toBe(true);
        for (const token of provider.issued) {
          expect(write.value).not.toContain(token);
        }
      }
    }
    expect(writes.some((write) => write.area === 'cookie')).toBe(false);
  });
});
