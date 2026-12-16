// "Manage access" in a server project's row menu: the share dialog for the
// server project, through /server/projects/{id}/access.
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { api, renderApp } from '@/test/render';
import { connectedHandlers, signedIn } from '../../testData';

function accessHandlers(calls: string[]) {
  return [
    http.get(api('/server/projects/sp-ml/access'), () =>
      HttpResponse.json({
        server_project_id: 'sp-ml',
        role: 'edit',
        can_manage: false,
        shares: [
          {
            subject: { kind: 'user', id: 'u-alex', name: 'alex.kim' },
            role: 'owner',
          },
          {
            subject: { kind: 'user', id: 'u-sam.garcia', name: 'sam.garcia' },
            role: 'edit',
          },
          {
            subject: { kind: 'group', id: 'g-team', name: 'team-jatic' },
            role: 'view',
          },
        ],
      }),
    ),
    http.get(api('/server/projects/sp-oci/access'), () =>
      HttpResponse.json({
        server_project_id: 'sp-oci',
        role: 'owner',
        can_manage: true,
        shares: [
          {
            subject: { kind: 'user', id: 'u-sam.garcia', name: 'sam.garcia' },
            role: 'owner',
          },
        ],
      }),
    ),
    http.put(
      api('/server/projects/:id/access/:kind/:subject'),
      async ({ params, request }) => {
        const { role } = (await request.json()) as { role: string };
        calls.push(`PUT ${params.id} ${params.kind}/${params.subject} ${role}`);
        return HttpResponse.json({
          subject: {
            kind: params.kind,
            id: params.subject,
            name: 'jordan.lee',
          },
          role,
          changed: true,
          previous_role: null,
        });
      },
    ),
    http.get(api('/server/users'), () =>
      HttpResponse.json({
        users: [{ id: 'u-jordan', username: 'jordan.lee' }],
        next_cursor: '',
      }),
    ),
    http.get(api('/server/groups'), () =>
      HttpResponse.json({ groups: [], next_cursor: '' }),
    ),
  ];
}

describe('Manage access on the Server page', () => {
  it('opens the dialog read-only for Can edit, and gives focus back to the row', async () => {
    const calls: string[] = [];
    const { user } = renderApp('/server', [
      ...accessHandlers(calls),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'ml-baseline' }, { timeout: 5000 });
    const more = screen.getByRole('button', {
      name: 'More actions for ml-baseline',
    });
    await user.click(more);
    await user.click(
      await screen.findByRole('menuitem', { name: 'Manage access' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Share ml-baseline',
    });
    expect(
      await within(dialog).findByText('sam.garcia (you)'),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      'Only owners and server admins can change who has access.',
    );
    expect(
      within(dialog).queryByLabelText('Add people or groups'),
    ).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    await waitFor(() => expect(more).toHaveFocus());
  });

  it('lets an owner give access to the server project', async () => {
    const calls: string[] = [];
    const { user } = renderApp('/server', [
      ...accessHandlers(calls),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'ml-baseline' }, { timeout: 5000 });
    await user.click(
      screen.getByRole('button', { name: 'More actions for oci_registry' }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Manage access' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Share oci_registry',
    });
    await within(dialog).findByText('sam.garcia (you)');
    await user.type(
      within(dialog).getByLabelText('Add people or groups'),
      'jor',
    );
    await user.click(await screen.findByRole('option', { name: 'jordan.lee' }));
    await user.click(within(dialog).getByRole('button', { name: 'Share' }));
    expect(
      await within(
        screen.getByRole('region', { name: 'Notifications' }),
      ).findByText('Shared oci_registry'),
    ).toBeInTheDocument();
    expect(calls).toEqual(['PUT sp-oci user/u-jordan view']);
  });

  it('is disabled while the server is unreachable', async () => {
    renderApp('/server', [
      ...accessHandlers([]),
      ...connectedHandlers({
        ...signedIn,
        unreachable_since: new Date().toISOString(),
      }),
    ]);
    await screen.findByRole('cell', { name: 'ml-baseline' }, { timeout: 5000 });
    // The page disables the row menu itself while the server is unavailable.
    expect(
      screen.getByRole('button', { name: 'More actions for ml-baseline' }),
    ).toBeDisabled();
  });
});
