// Connect server and sign in. The e2e team server has dummy sign-in, so
// the browser (device) sign-in is covered here, against MSW, and nowhere
// else.
import { screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { api, refusal, renderApp } from '@/test/render';
import { tokenWrites } from '@/test/storage';
import { signedIn } from './testData';

const TOKEN =
  'eyJhbGciOiJub25lIn0.eyJ1c2VyIjoic2FtLmdhcmNpYSJ9.c2VjcmV0LXNpZ25hdHVyZQ';

/** The handlers of a server that is not connected yet and then is. */
function serverHandlers({
  auth = 'oidc' as 'oidc' | 'dummy',
  signInStatus = () =>
    HttpResponse.json({ status: 'pending', connection: null }) as Response,
} = {}) {
  const calls = {
    connected: false,
    probes: [] as string[],
    starts: 0,
    cancels: [] as string[],
    connects: [] as unknown[],
  };
  const handlers = [
    http.get(api('/server'), () =>
      HttpResponse.json({
        connection: calls.connected ? signedIn : null,
        linked_projects: 0,
      }),
    ),
    http.get(api('/server/projects'), () =>
      HttpResponse.json({
        projects: [],
        synced_at: signedIn.projects_synced_at,
      }),
    ),
    http.post(api('/server/probe'), async ({ request }) => {
      const body = (await request.json()) as { url: string };
      calls.probes.push(body.url);
      if (body.url.includes('nowhere')) {
        return refusal(502, 'server_unreachable', 'unreachable', {
          host: 'nowhere.example.com',
        });
      }
      if (body.url.includes('not-nebi')) {
        return refusal(502, 'unsupported_server', 'unsupported', {
          host: 'not-nebi.example.com',
        });
      }
      if (body.url.includes(' ')) return refusal(422, 'invalid_server_url');
      return HttpResponse.json({ url: 'https://nebi.openteams.ai', auth });
    }),
    http.post(api('/server/sign-ins'), () => {
      calls.starts += 1;
      return HttpResponse.json(
        {
          id: `si-${calls.starts}`,
          user_code: 'WDJB-MJHT',
          verification_uri: 'https://id.example.com/device',
          verification_uri_complete:
            'https://id.example.com/device?user_code=WDJB-MJHT',
          expires_at: new Date(Date.now() + 600_000).toISOString(),
        },
        { status: 201 },
      );
    }),
    http.get(api('/server/sign-ins/:id'), () => {
      const answer = signInStatus();
      return answer;
    }),
    http.delete(api('/server/sign-ins/:id'), ({ params }) => {
      calls.cancels.push(String(params.id));
      return new HttpResponse(null, { status: 204 });
    }),
    http.post(api('/server/connect'), async ({ request }) => {
      const body = (await request.json()) as { url: string; token: string };
      calls.connects.push(body);
      if (body.token === 'eyJ.bad') {
        return refusal(409, 'server_auth_failed');
      }
      calls.connected = true;
      return HttpResponse.json({ connection: signedIn });
    }),
  ];
  return { calls, handlers };
}

async function openConnect(handlers: Parameters<typeof renderApp>[1]) {
  const rendered = renderApp('/server', handlers);
  await rendered.user.click(
    await screen.findByRole('button', { name: 'Connect server' }),
  );
  const dialog = await screen.findByRole('dialog', { name: 'Connect server' });
  return { ...rendered, dialog };
}

describe('Connect server', () => {
  it('asks for an address', async () => {
    const { calls, handlers } = serverHandlers();
    const { user, dialog } = await openConnect(handlers);
    expect(
      within(dialog).getByText(
        'You can connect to one server at a time. Your browser opens next to sign in.',
      ),
    ).toBeInTheDocument();
    const field = within(dialog).getByLabelText('Server URL');
    expect(field).toHaveFocus();
    expect(field).toHaveAttribute('placeholder', 'nebi.example.com');
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    expect(within(dialog).getByText('Enter a server address.')).toBeVisible();
    expect(field).toHaveAttribute('aria-invalid', 'true');
    expect(calls.probes).toEqual([]);
  });

  it.each([
    [
      'nowhere.example.com',
      'Couldn’t reach nowhere.example.com. Check the address and your network, then try again.',
    ],
    [
      'not-nebi.example.com',
      'not-nebi.example.com answered, but it isn’t a Nebi server this app can use.',
    ],
    [
      'not a url',
      'That doesn’t look like a server address. Try nebi.example.com.',
    ],
  ])('says why %s was refused', async (typed, text) => {
    const { handlers } = serverHandlers();
    const { user, dialog } = await openConnect(handlers);
    await user.type(within(dialog).getByLabelText('Server URL'), typed);
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    expect(await within(dialog).findByText(text)).toBeInTheDocument();
    expect(
      screen.getByRole('dialog', { name: 'Connect server' }),
    ).toBeInTheDocument();
  });

  it('signs in with the browser: the code, then the connection', async () => {
    let approved = false;
    const { calls, handlers } = serverHandlers({
      signInStatus: () =>
        HttpResponse.json(
          approved
            ? { status: 'approved', connection: signedIn }
            : { status: 'pending', connection: null },
        ) as Response,
    });
    const { user, dialog } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const signIn = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    expect(calls.probes).toEqual(['nebi.openteams.ai']);
    expect(
      within(signIn).getByRole('tab', { name: 'Browser', selected: true }),
    ).toBeInTheDocument();
    expect(within(signIn).getByText('Code W D J B - M J H T')).toBeVisible();
    expect(
      within(signIn).getByText(
        /Waiting for confirmation\. The code expires in/,
      ),
    ).toHaveTextContent(/expires in (10:00|9:5\d)\./);
    const open = within(signIn).getByRole('link', {
      name: 'Open sign-in page',
    });
    expect(open).toHaveAttribute(
      'href',
      'https://id.example.com/device?user_code=WDJB-MJHT',
    );
    expect(open).toHaveAttribute('target', '_blank');
    approved = true;
    calls.connected = true;
    await waitFor(
      () =>
        expect(
          screen.queryByRole('dialog', {
            name: 'Sign in to nebi.openteams.ai',
          }),
        ).not.toBeInTheDocument(),
      { timeout: 3000 },
    );
    expect(
      await screen.findByText('Nothing is shared with you on this server yet.'),
    ).toBeInTheDocument();
    // An approved sign-in is not cancelled.
    expect(calls.cancels).toEqual([]);
  });

  it('says a refused sign-in was refused, and gets a new code', async () => {
    const { calls, handlers } = serverHandlers({
      signInStatus: () => refusal(409, 'sign_in_denied') as Response,
    });
    const { user, dialog } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const refused = await screen.findByRole('dialog', {
      name: 'Sign-in refused',
    });
    expect(refused).toHaveTextContent(
      'The sign-in was refused in the browser. Nothing was saved.',
    );
    await user.click(
      within(refused).getByRole('button', { name: 'Get a new code' }),
    );
    await waitFor(() => expect(calls.starts).toBe(2));
  });

  it('says an expired code expired', async () => {
    const { handlers } = serverHandlers({
      signInStatus: () => refusal(410, 'sign_in_expired') as Response,
    });
    const { user, dialog } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    expect(
      await screen.findByRole('dialog', { name: 'Sign-in code expired' }),
    ).toHaveTextContent(
      'The code wasn’t confirmed in time. Nothing was saved.',
    );
  });

  it('says a sign-in the server did not accept failed', async () => {
    const { handlers } = serverHandlers({
      signInStatus: () => refusal(409, 'server_auth_failed') as Response,
    });
    const { user, dialog } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    expect(
      await screen.findByRole('dialog', { name: 'Sign-in failed' }),
    ).toHaveTextContent(
      'The server didn’t accept the sign-in. Nothing was saved.',
    );
  });

  it('cancels the pending sign-in when the dialog closes', async () => {
    const { calls, handlers } = serverHandlers();
    const { user, dialog } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const signIn = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    await user.click(within(signIn).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(calls.cancels).toEqual(['si-1']));
  });

  it('cancels a sign-in that was still starting when the dialog closed', async () => {
    const { calls, handlers } = serverHandlers();
    const { user, dialog } = await openConnect([
      http.post(api('/server/sign-ins'), async () => {
        calls.starts += 1;
        await delay(200);
        return HttpResponse.json(
          {
            id: `si-${calls.starts}`,
            user_code: 'WDJB-MJHT',
            verification_uri: 'https://id.example.com/device',
            expires_at: new Date(Date.now() + 600_000).toISOString(),
          },
          { status: 201 },
        );
      }),
      ...handlers,
    ]);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    await waitFor(() => expect(calls.starts).toBe(1));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Connect server' }),
      ).not.toBeInTheDocument(),
    );
    await waitFor(() => expect(calls.cancels).toEqual(['si-1']));
  });

  it('reads the connection again when a sign-in was approved as it was cancelled', async () => {
    const { calls, handlers } = serverHandlers();
    const { user, dialog } = await openConnect([
      http.delete(api('/server/sign-ins/:id'), ({ params }) => {
        calls.cancels.push(String(params.id));
        calls.connected = true;
        return refusal(409, 'sign_in_approved');
      }),
      ...handlers,
    ]);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const signIn = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    await user.click(within(signIn).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(calls.cancels).toEqual(['si-1']));
    expect(
      await screen.findByText('Nothing is shared with you on this server yet.'),
    ).toBeInTheDocument();
  });

  it('connects with a pasted token, sent once and kept nowhere', async () => {
    const { calls, handlers } = serverHandlers();
    const { user, dialog, queryClient } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const signIn = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    await user.click(within(signIn).getByRole('tab', { name: 'API token' }));
    expect(
      within(signIn).getByText(
        'Paste an API token from your organization’s sign-in provider.',
      ),
    ).toBeVisible();
    const field = within(signIn).getByLabelText('API token', {
      selector: 'input',
    });
    expect(field).toHaveAttribute('type', 'password');
    expect(field).toHaveAccessibleDescription('Tokens expire quickly.');
    const submit = within(signIn).getByRole('button', { name: 'Sign in' });
    expect(submit).toBeDisabled();
    await user.click(field);
    await user.paste(TOKEN);
    await user.click(
      within(signIn).getByRole('button', { name: 'Show token' }),
    );
    expect(field).toHaveAttribute('type', 'text');
    await user.click(submit);
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Sign in to nebi.openteams.ai' }),
      ).not.toBeInTheDocument(),
    );
    expect(calls.connects).toEqual([
      { url: 'https://nebi.openteams.ai', token: TOKEN },
    ]);
    // The pending browser sign-in is dropped.
    await waitFor(() => expect(calls.cancels).toEqual(['si-1']));
    // Kept nowhere: not in web storage or a cookie, nor in the query client.
    expect(tokenWrites()).toEqual([]);
    const cached = JSON.stringify([
      queryClient
        .getQueryCache()
        .getAll()
        .map((q) => q.state),
      queryClient
        .getMutationCache()
        .getAll()
        .map((m) => m.state),
    ]);
    expect(cached).not.toContain('eyJ');
  });

  it('shows a token the server refused at the field', async () => {
    const { handlers } = serverHandlers();
    const { user, dialog } = await openConnect(handlers);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const signIn = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    await user.click(within(signIn).getByRole('tab', { name: 'API token' }));
    const field = within(signIn).getByLabelText('API token', {
      selector: 'input',
    });
    await user.click(field);
    await user.paste('eyJ.bad');
    await user.click(within(signIn).getByRole('button', { name: 'Sign in' }));
    expect(
      await within(signIn).findByText(
        'This token isn’t valid or has expired. Paste a new one.',
      ),
    ).toBeInTheDocument();
    expect(field).toHaveAttribute('aria-invalid', 'true');
    expect(
      within(signIn).queryByRole('button', { name: 'Show token' }),
    ).not.toBeInTheDocument();
  });

  it('gives a dummy server the token field alone', async () => {
    const { calls, handlers } = serverHandlers({ auth: 'dummy' });
    const { user, dialog } = await openConnect(handlers);
    await user.type(within(dialog).getByLabelText('Server URL'), 'localhost');
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    const signIn = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    expect(within(signIn).queryByRole('tab')).not.toBeInTheDocument();
    expect(
      within(signIn).queryByLabelText(/username/i),
    ).not.toBeInTheDocument();
    expect(
      within(signIn).getByLabelText('API token', { selector: 'input' }),
    ).toHaveFocus();
    expect(calls.starts).toBe(0);
    await user.paste(TOKEN);
    await user.click(within(signIn).getByRole('button', { name: 'Sign in' }));
    await waitFor(() => expect(calls.connects).toHaveLength(1));
    expect(tokenWrites()).toEqual([]);
  });

  it('shows Connecting… while the server is probed', async () => {
    const { handlers } = serverHandlers();
    const { user, dialog } = await openConnect([
      http.post(api('/server/probe'), async () => {
        await delay(200);
        return HttpResponse.json({
          url: 'https://nebi.openteams.ai',
          auth: 'oidc',
        });
      }),
      ...handlers,
    ]);
    await user.type(
      within(dialog).getByLabelText('Server URL'),
      'nebi.openteams.ai',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Connect' }));
    expect(
      await within(dialog).findByRole('button', { name: /Connecting…/ }),
    ).toBeInTheDocument();
  });
});
