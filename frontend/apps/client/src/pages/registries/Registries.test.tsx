import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ghcr, harbor, quay } from '@/features/publish/fixtures';
import { api, refusal, renderApp } from '@/test/render';

const list = (registries = [ghcr, harbor, quay], secret_store = 'keyring') =>
  http.get(api('/registries'), () =>
    HttpResponse.json({ registries, secret_store }),
  );

async function openPage(handlers = [list()]) {
  const rendered = renderApp('/registries', handlers);
  await screen.findByRole('heading', { level: 1, name: 'Registries' });
  return rendered;
}

/** What the query client's mutation cache holds, as text. */
function mutationState(
  queryClient: ReturnType<typeof renderApp>['queryClient'],
) {
  return JSON.stringify(
    queryClient
      .getMutationCache()
      .getAll()
      .map((m) => m.state),
  );
}

async function openMenu(
  user: ReturnType<typeof renderApp>['user'],
  name: string,
  item: 'Edit' | 'Remove',
) {
  await user.click(
    await screen.findByRole('button', { name: `More actions for ${name}` }),
  );
  await user.click(await screen.findByRole('menuitem', { name: item }));
  return screen.findByRole('dialog', {
    name: item === 'Edit' ? `Edit ${name}` : `Remove ${name}?`,
  });
}

describe('the Registries page', () => {
  it('lists the registries: name, address, username, whether a password is saved', async () => {
    await openPage([
      list([
        ghcr,
        harbor,
        {
          ...quay,
          id: 'r-local',
          name: 'Local',
          host: 'localhost:5000',
          plain_http: true,
          namespace: '',
        },
      ]),
    ]);
    const table = await screen.findByRole('table', { name: 'Registries' });
    const rows = within(table).getAllByRole('row');
    expect(
      within(rows[0])
        .getAllByRole('columnheader')
        .map((h) => h.textContent),
    ).toEqual(['Name', 'Address', 'Username', 'Password', 'Actions']);
    expect(rows[1]).toHaveTextContent('GitHub Container Registry');
    expect(rows[1]).toHaveTextContent('ghcr.io/example-org');
    expect(rows[1]).toHaveTextContent('sam');
    expect(rows[1]).toHaveTextContent('Saved');
    expect(rows[2]).toHaveTextContent('Doesn’t delete published content');
    expect(rows[3]).toHaveTextContent('http://localhost:5000');
    expect(rows[3]).toHaveTextContent('Anonymous');
    expect(rows[3]).toHaveTextContent('None');
    expect(
      screen.getByText(
        'Passwords and tokens are kept in this computer’s keyring.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Add a registry' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Import from registry' }),
    ).toBeInTheDocument();
  });

  it('shows a spinner while it first loads', async () => {
    renderApp('/registries', [
      http.get(api('/registries'), () => new Promise(() => {})),
    ]);
    expect(
      await screen.findByRole('status', { name: 'Loading the registries' }),
    ).toBeInTheDocument();
  });

  it('says why the registries could not be read, and tries again', async () => {
    let fail = true;
    const { user } = await openPage([
      http.get(api('/registries'), () =>
        fail
          ? refusal(409, 'secret_key_invalid')
          : HttpResponse.json({ registries: [ghcr], secret_store: 'keyring' }),
      ),
    ]);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t load the registries');
    expect(alert).toHaveTextContent(
      'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
    );
    fail = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(
      await screen.findByRole('table', { name: 'Registries' }),
    ).toBeInTheDocument();
  });

  it('keeps the list on screen when a background read fails', async () => {
    let fail = false;
    const { queryClient } = await openPage([
      http.get(api('/registries'), () =>
        fail
          ? refusal(500, 'secret_store_unavailable')
          : HttpResponse.json({ registries: [ghcr], secret_store: 'keyring' }),
      ),
    ]);
    await screen.findByRole('table', { name: 'Registries' });
    fail = true;
    await queryClient.refetchQueries();
    expect(
      screen.getByRole('table', { name: 'Registries' }),
    ).toBeInTheDocument();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('has an empty state that adds a registry or imports from one', async () => {
    await openPage([list([])]);
    expect(
      await screen.findByRole('heading', { name: 'No registries yet' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'Add a registry to publish versions to it and import projects from it.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole('button', { name: 'Add a registry' }),
    ).toHaveLength(1);
    expect(
      screen.getAllByRole('button', { name: 'Import from registry' }),
    ).toHaveLength(1);
  });

  it('warns when passwords cannot be saved on this machine', async () => {
    await openPage([list([quay], 'none')]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent(
      'Passwords can’t be saved on this machine',
    );
  });
});

describe('adding a registry', () => {
  async function openAdd(
    post: Parameters<typeof http.post>[1],
    store = 'keyring',
  ) {
    const bodies: unknown[] = [];
    const { user, queryClient } = await openPage([
      list([], store),
      http.post(api('/registries'), async (info) => {
        bodies.push(await info.request.clone().json());
        return post(info);
      }),
      http.post(
        api('/registries/:id/check'),
        () => new HttpResponse(null, { status: 204 }),
      ),
    ]);
    await user.click(
      await screen.findByRole('button', { name: 'Add a registry' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Add a registry',
    });
    return { user, dialog, bodies, queryClient };
  }

  it('sends the name, the address and the credentials once, and keeps no password', async () => {
    const { user, dialog, bodies, queryClient } = await openAdd(() =>
      HttpResponse.json(ghcr, { status: 201 }),
    );
    expect(
      within(dialog).getByText(
        'Kept in this computer’s keyring. Nebi never shows it again.',
      ),
    ).toBeInTheDocument();
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Name' }),
      'GitHub Container Registry',
    );
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Address' }),
      'ghcr.io/example-org',
    );
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Username' }),
      'sam',
    );
    await user.type(
      within(dialog).getByLabelText('Password or token'),
      's3cret-token',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Add registry' }),
    );
    await waitFor(() =>
      expect(bodies).toEqual([
        {
          name: 'GitHub Container Registry',
          url: 'ghcr.io/example-org',
          username: 'sam',
          secret: 's3cret-token',
        },
      ]),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Add a registry' }),
      ).toBeNull(),
    );
    expect(await screen.findByText('Registry added')).toBeInTheDocument();
    expect(mutationState(queryClient)).not.toContain('s3cret-token');
    expect(
      screen.getByRole('button', { name: 'Add a registry' }),
    ).toHaveFocus();
    // Opened again, it is empty.
    await user.click(screen.getByRole('button', { name: 'Add a registry' }));
    const again = await screen.findByRole('dialog', { name: 'Add a registry' });
    expect(within(again).getByLabelText('Password or token')).toHaveValue('');
  });

  it('asks for a name and an address before sending', async () => {
    const { user, dialog, bodies } = await openAdd(() =>
      HttpResponse.json(ghcr, { status: 201 }),
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Add registry' }),
    );
    expect(within(dialog).getByText('Enter a name.')).toBeInTheDocument();
    expect(
      within(dialog).getByText('Enter the registry’s address.'),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole('textbox', { name: 'Name' }),
    ).toHaveAttribute('aria-invalid', 'true');
    expect(bodies).toEqual([]);
  });

  it('cannot take a password where none can be saved', async () => {
    const { dialog } = await openAdd(() => HttpResponse.json(ghcr), 'none');
    expect(within(dialog).getByLabelText('Password or token')).toBeDisabled();
  });

  it.each([
    ['name_taken', 409, 'Name', 'A registry with that name already exists.'],
    [
      'invalid_registry',
      422,
      'Address',
      'Check the registry’s name, URL and namespace.',
    ],
    [
      'secret_store_not_configured',
      409,
      'Password or token',
      'This machine has no keyring to keep the password in. Set NEBI_SECRETS_KEY, or add the registry without one.',
    ],
  ])('shows %s at its field', async (code, status, field, text) => {
    const { user, dialog } = await openAdd(() => refusal(status, code));
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'X');
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Address' }),
      'x.io',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Add registry' }),
    );
    expect(await within(dialog).findByText(text)).toBeInTheDocument();
    expect(within(dialog).getByLabelText(field)).toHaveAttribute(
      'aria-invalid',
      'true',
    );
  });

  it.each([
    [
      'secret_key_invalid',
      409,
      'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
    ],
    [
      'secret_store_unavailable',
      500,
      'Nebi couldn’t read or write its stored secrets.',
    ],
    ['body_too_large', 413, 'That is too large to send.'],
  ])('shows %s in the dialog', async (code, status, text) => {
    const { user, dialog } = await openAdd(() => refusal(status, code));
    await user.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'X');
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Address' }),
      'x.io',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Add registry' }),
    );
    const banner = await within(dialog).findByRole('alert');
    expect(banner).toHaveTextContent('The registry wasn’t added');
    expect(banner).toHaveTextContent(text);
  });
});

describe('a registry’s row', () => {
  it('tests the connection and says how it went', async () => {
    let answer: () => Response = () => new HttpResponse(null, { status: 204 });
    const { user } = await openPage([
      list([ghcr, quay]),
      http.post(api('/registries/:id/check'), () => answer()),
    ]);
    const group = await screen.findByRole('group', {
      name: 'Actions for GitHub Container Registry',
    });
    await user.click(
      within(group).getByRole('button', { name: 'Test connection' }),
    );
    expect(await screen.findByText('Connected to ghcr.io')).toBeInTheDocument();
    expect(
      screen.getByText('The registry accepted the saved credentials.'),
    ).toBeInTheDocument();
    answer = () => refusal(409, 'registry_auth_failed');
    const quayGroup = screen.getByRole('group', { name: 'Actions for Quay' });
    await user.click(
      within(quayGroup).getByRole('button', { name: 'Test connection' }),
    );
    // An error toast is high priority: it is also read out from a live
    // region, so its text is on the page twice.
    expect(
      (await screen.findAllByText('Couldn’t connect to quay.io'))[0],
    ).toBeInTheDocument();
    expect(
      screen.getAllByText(
        'The registry refused the saved credentials. Update them, then try again.',
      )[0],
    ).toBeInTheDocument();
    answer = () => refusal(502, 'registry_unreachable');
    await user.click(
      within(quayGroup).getByRole('button', { name: 'Test connection' }),
    );
    expect(
      (
        await screen.findAllByText(
          'The registry couldn’t be reached. Check the address and your network.',
        )
      )[0],
    ).toBeInTheDocument();
  });

  it('edits only what changed, never showing the saved password', async () => {
    const bodies: unknown[] = [];
    const { user } = await openPage([
      list([ghcr]),
      http.patch(api('/registries/:id'), async ({ request }) => {
        bodies.push(await request.json());
        return HttpResponse.json({ ...ghcr, name: 'GHCR' });
      }),
    ]);
    const dialog = await openMenu(user, 'GitHub Container Registry', 'Edit');
    expect(dialog).toHaveAccessibleName('Edit GitHub Container Registry');
    expect(
      within(dialog).getByRole('textbox', { name: 'Address' }),
    ).toHaveValue('ghcr.io');
    expect(
      within(dialog).getByRole('textbox', { name: 'Namespace' }),
    ).toHaveValue('example-org');
    const password = within(dialog).getByLabelText('New password or token');
    expect(password).toHaveValue('');
    expect(
      within(dialog).getByText(
        'A password is saved. Leave this empty to keep it.',
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled();
    const name = within(dialog).getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'GHCR');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(bodies).toEqual([{ name: 'GHCR' }]));
    expect(await screen.findByText('GHCR saved')).toBeInTheDocument();
    await waitFor(() =>
      expect(
        screen.getByRole('button', {
          name: 'More actions for GitHub Container Registry',
        }),
      ).toHaveFocus(),
    );
  });

  it('replaces or removes the saved password', async () => {
    const bodies: unknown[] = [];
    const { user, queryClient } = await openPage([
      list([ghcr]),
      http.patch(api('/registries/:id'), async ({ request }) => {
        bodies.push(await request.json());
        return HttpResponse.json(ghcr);
      }),
    ]);
    let dialog = await openMenu(user, 'GitHub Container Registry', 'Edit');
    await user.type(
      within(dialog).getByLabelText('New password or token'),
      'new-token',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(bodies).toEqual([{ secret: 'new-token' }]));
    expect(mutationState(queryClient)).not.toContain('new-token');
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: /^Edit/ })).toBeNull(),
    );

    dialog = await openMenu(user, 'GitHub Container Registry', 'Edit');
    await user.click(
      within(dialog).getByRole('button', { name: 'Remove the saved password' }),
    );
    expect(
      within(dialog).getByLabelText('New password or token'),
    ).toBeDisabled();
    expect(
      within(dialog).getByText('The saved password is removed when you save.'),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(bodies[1]).toEqual({ secret: '' }));
  });

  it('asks the registry again about unpublishing, once it said it cannot', async () => {
    const bodies: unknown[] = [];
    const { user } = await openPage([
      list([harbor]),
      http.patch(api('/registries/:id'), async ({ request }) => {
        bodies.push(await request.json());
        return HttpResponse.json(harbor);
      }),
    ]);
    const dialog = await openMenu(user, 'Internal Harbor', 'Edit');
    await user.click(
      within(dialog).getByRole('switch', { name: 'Try unpublishing again' }),
    );
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(bodies).toEqual([{ reset_unpublish: true }]));
  });

  it.each([
    ['name_taken', 409, 'Name', 'A registry with that name already exists.'],
    [
      'invalid_registry',
      422,
      'Namespace',
      'Check the registry’s name, URL and namespace.',
    ],
  ])(
    'shows the edit refusal %s at its field',
    async (code, status, field, text) => {
      const { user } = await openPage([
        list([ghcr]),
        http.patch(api('/registries/:id'), () => refusal(status, code)),
      ]);
      const dialog = await openMenu(user, 'GitHub Container Registry', 'Edit');
      await user.type(
        within(dialog).getByRole('textbox', { name: field }),
        'x',
      );
      await user.click(within(dialog).getByRole('button', { name: 'Save' }));
      expect(await within(dialog).findByText(text)).toBeInTheDocument();
      expect(
        within(dialog).getByRole('textbox', { name: field }),
      ).toHaveAttribute('aria-invalid', 'true');
    },
  );

  it.each([
    [
      'not_found',
      404,
      'That doesn’t exist any more. It may have been deleted.',
    ],
    [
      'secret_key_invalid',
      409,
      'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
    ],
    [
      'secret_store_unavailable',
      500,
      'Nebi couldn’t read or write its stored secrets.',
    ],
  ])('shows the edit refusal %s in the dialog', async (code, status, text) => {
    const { user } = await openPage([
      list([ghcr]),
      http.patch(api('/registries/:id'), () => refusal(status, code)),
    ]);
    const dialog = await openMenu(user, 'GitHub Container Registry', 'Edit');
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Username' }),
      'x',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const banner = await within(dialog).findByRole('alert');
    expect(banner).toHaveTextContent('The changes weren’t saved');
    expect(banner).toHaveTextContent(text);
  });

  it('removes a registry after asking, saying what stays', async () => {
    let removed = '';
    const { user } = await openPage([
      list([ghcr]),
      http.delete(api('/registries/:id'), ({ params }) => {
        removed = String(params.id);
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    const dialog = await openMenu(user, 'GitHub Container Registry', 'Remove');
    expect(dialog).toHaveAccessibleName('Remove GitHub Container Registry?');
    expect(dialog).toHaveTextContent(
      'Its saved username and password are deleted from this machine. What was published to it stays in the registry',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Remove registry' }),
    );
    await waitFor(() => expect(removed).toBe('r-ghcr'));
    expect(
      await screen.findByText('GitHub Container Registry removed'),
    ).toBeInTheDocument();
  });

  it.each([
    [
      'not_found',
      404,
      'That doesn’t exist any more. It may have been deleted.',
    ],
    [
      'secret_key_invalid',
      409,
      'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
    ],
    [
      'secret_store_unavailable',
      500,
      'Nebi couldn’t read or write its stored secrets.',
    ],
  ])(
    'shows the remove refusal %s in the dialog',
    async (code, status, text) => {
      const { user } = await openPage([
        list([ghcr]),
        http.delete(api('/registries/:id'), () => refusal(status, code)),
      ]);
      const dialog = await openMenu(
        user,
        'GitHub Container Registry',
        'Remove',
      );
      await user.click(
        within(dialog).getByRole('button', { name: 'Remove registry' }),
      );
      const banner = await within(dialog).findByRole('alert');
      expect(banner).toHaveTextContent('The registry wasn’t removed');
      expect(banner).toHaveTextContent(text);
    },
  );
});
