// Manage access from the project page's Share, against a fake of the
// client API's access routes: who has access, give, change, remove, the
// search, every refusal in the error map's words, the read-only form, and
// removing your own access. The server decides; the dialog shows its
// answers and claims nothing it did not answer.
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Schemas } from '@/api/types';
import { ERROR_TEXT } from '@/lib/errors';
import {
  projectHandlers,
  resetPageState,
} from '@/pages/project-detail/testing';
import { server } from '@/test/msw';
import { api, refusal, renderApp } from '@/test/render';

beforeEach(resetPageState);

type Role = 'owner' | 'edit' | 'view';
type Kind = 'user' | 'group';

interface Share {
  kind: Kind;
  id: string;
  name: string;
  role: Role;
}

const SAM: Share = {
  kind: 'user',
  id: 'u-sam',
  name: 'sam.garcia',
  role: 'owner',
};
const ALEX: Share = {
  kind: 'user',
  id: 'u-alex',
  name: 'alex.kim',
  role: 'edit',
};
const TEAM: Share = {
  kind: 'group',
  id: 'g-team',
  name: 'team-jatic',
  role: 'view',
};

const USERS = [
  { id: 'u-jordan', username: 'jordan.lee' },
  { id: 'u-joaquin', username: 'joaquin.ruiz' },
  { id: 'u-alex', username: 'alex.kim' },
];
const GROUPS = [{ id: 'g-jobs', name: 'team-jobs' }];

const connection: Schemas['api.ServerConnection'] = {
  url: 'https://nebi.openteams.ai',
  auth: 'dummy',
  user_id: 'u-sam',
  username: 'sam.garcia',
  signed_in_as: 'sam.garcia',
};

interface FakeOptions {
  shares?: Share[];
  canManage?: boolean;
  /** Answers the next write with this refusal instead of applying it. */
  refuse?: () => Response;
  /** The caller can no longer see the project once their share is gone. */
  lockOutWhenMine?: boolean;
  status?: 'ok' | 'gone' | 'denied';
  serverConnection?: Schemas['api.ServerConnection'];
}

/** The client API of a project linked to a server, with its access in memory. */
function fakeServer(options: FakeOptions = {}) {
  const state = {
    shares: [...(options.shares ?? [SAM, ALEX, TEAM])],
    canManage: options.canManage ?? true,
    refuse: options.refuse,
    locked: false,
  };
  const calls: string[] = [];
  /** The access list as the caller may read it: null when they cannot. */
  const access = () => {
    if (state.locked) return null;
    return {
      server_project_id: 'sp-1',
      role: state.canManage ? 'owner' : 'view',
      can_manage: state.canManage,
      shares: [...state.shares]
        .sort((a, b) =>
          a.kind === b.kind
            ? a.name.localeCompare(b.name)
            : a.kind === 'user'
              ? -1
              : 1,
        )
        .map((s) => ({
          subject: { kind: s.kind, id: s.id, name: s.name },
          role: s.role,
          given_by: { id: 'u-sam', username: 'sam.garcia' },
          given_at: '2026-12-11T10:00:00Z',
        })),
    };
  };
  const list = () => {
    const body = access();
    return body ? HttpResponse.json(body) : refusal(409, 'forbidden');
  };
  const handlers = [
    http.get(api('/server'), () =>
      HttpResponse.json({
        connection: options.serverConnection ?? connection,
        linked_projects: 1,
      }),
    ),
    http.get(api('/projects/p-1/sync'), () =>
      HttpResponse.json({ link: { id: 'l-1' }, state: 'in_sync', tags: [] }),
    ),
    http.post(api('/projects/p-1/sync/refresh'), () => {
      calls.push('POST sync/refresh');
      return refusal(409, 'server_denied');
    }),
    http.post(api('/server/projects/refresh'), () => {
      calls.push('POST server/projects/refresh');
      return HttpResponse.json({ projects: [] });
    }),
    http.get(api('/projects/p-1/access'), () => {
      calls.push('GET access');
      return list();
    }),
    http.put(
      api('/projects/p-1/access/:kind/:id'),
      async ({ params, request }) => {
        const { role } = (await request.json()) as { role: Role };
        calls.push(`PUT ${params.kind}/${params.id} ${role}`);
        if (state.refuse) {
          const answer = state.refuse();
          state.refuse = undefined;
          return answer;
        }
        const kind = params.kind as Kind;
        const id = params.id as string;
        const before = state.shares.find((s) => s.kind === kind && s.id === id);
        const name =
          before?.name ??
          USERS.find((u) => u.id === id)?.username ??
          GROUPS.find((g) => g.id === id)?.name ??
          '';
        state.shares = [
          ...state.shares.filter((s) => !(s.kind === kind && s.id === id)),
          { kind, id, name, role },
        ];
        // The answer holds the list after the write.
        return HttpResponse.json({
          share: {
            subject: { kind, id, name },
            role,
            given_by: { id: 'u-sam', username: 'sam.garcia' },
            given_at: '2026-12-15T10:00:00Z',
          },
          changed: before?.role !== role,
          previous_role: before?.role ?? null,
          access: access(),
        });
      },
    ),
    http.delete(api('/projects/p-1/access/:kind/:id'), ({ params }) => {
      calls.push(`DELETE ${params.kind}/${params.id}`);
      if (state.refuse) {
        const answer = state.refuse();
        state.refuse = undefined;
        return answer;
      }
      const before = state.shares.find(
        (s) => s.kind === params.kind && s.id === params.id,
      );
      state.shares = state.shares.filter((s) => s !== before);
      if (options.lockOutWhenMine && params.id === 'u-sam') state.locked = true;
      // The answer holds the list after the write, or null when the
      // caller can no longer view the project.
      return HttpResponse.json({
        share: null,
        changed: !!before,
        previous_role: before?.role ?? null,
        access: access(),
      });
    }),
    http.get(api('/server/users'), ({ request }) => {
      const url = new URL(request.url);
      const search = url.searchParams.get('search') ?? '';
      calls.push(`GET users ${search} ${url.searchParams.get('limit')}`);
      return HttpResponse.json({
        users: USERS.filter((u) => u.username.includes(search)),
        next_cursor: '',
      });
    }),
    http.get(api('/server/groups'), ({ request }) => {
      const search = new URL(request.url).searchParams.get('search') ?? '';
      return HttpResponse.json({
        groups: GROUPS.filter((g) => g.name.includes(search)),
        next_cursor: '',
      });
    }),
    ...projectHandlers({
      project: {
        server_links: [
          {
            id: 'l-1',
            active: true,
            status: options.status ?? 'ok',
            server_project_id: 'sp-1',
            server_project_name: 'Project_1',
          },
        ],
      },
    }),
  ];
  return { state, calls, handlers };
}

async function openShare(fake: ReturnType<typeof fakeServer>) {
  const view = renderApp('/projects/p-1', fake.handlers);
  await screen.findByRole(
    'heading',
    { level: 1, name: 'Project_1' },
    { timeout: 5000 },
  );
  const share = screen.getByRole('button', { name: 'Share' });
  await waitFor(() => expect(share).toBeEnabled());
  await view.user.click(share);
  const dialog = await screen.findByRole('dialog', { name: 'Share Project_1' });
  return { ...view, dialog };
}

const notifications = () =>
  screen.getByRole('region', { name: 'Notifications' });

/** The row of "Who has access" for a name. */
function rowOf(dialog: HTMLElement, name: string) {
  const list = within(dialog).getByRole('list');
  const row = within(list)
    .getAllByRole('listitem')
    .find((item) => item.textContent?.includes(name));
  if (!row) throw new Error(`no row for ${name}`);
  return row;
}

describe('Manage access from the project page', () => {
  it('lists who has access, as the server answered', async () => {
    const fake = fakeServer();
    const { dialog } = await openShare(fake);
    expect(
      within(dialog).getByText(
        'People and groups you add can open this project on the server.',
      ),
    ).toBeInTheDocument();
    await within(dialog).findByText('sam.garcia (you)');
    // The last owner has no menu.
    expect(rowOf(dialog, 'sam.garcia')).toHaveTextContent('Owner');
    expect(
      within(rowOf(dialog, 'sam.garcia')).queryByRole('button'),
    ).not.toBeInTheDocument();
    expect(
      within(rowOf(dialog, 'alex.kim')).getByRole('button', {
        name: 'Access for alex.kim: Can edit',
      }),
    ).toBeInTheDocument();
    expect(rowOf(dialog, 'team-jatic')).toHaveTextContent('Group');
    // The field to add someone has focus once the server said the caller
    // may manage, as the prototype opens.
    await waitFor(() =>
      expect(
        within(dialog).getByLabelText('Add people or groups'),
      ).toHaveFocus(),
    );
  });

  it('searches once the typing stops, and gives a role with Undo', async () => {
    const fake = fakeServer();
    const { dialog, user } = await openShare(fake);
    await within(dialog).findByText('sam.garcia (you)');
    await user.type(
      within(dialog).getByLabelText('Add people or groups'),
      'jo',
    );
    const option = await screen.findByRole('option', { name: 'jordan.lee' });
    expect(
      screen.getByRole('option', { name: /team-jobs/ }),
    ).toBeInTheDocument();
    // One search for "jo", not one per key, with at most 10 of each.
    expect(fake.calls.filter((c) => c.startsWith('GET users'))).toEqual([
      'GET users jo 10',
    ]);
    await user.click(option);
    const reads = fake.calls.filter((c) => c === 'GET access').length;
    await user.click(within(dialog).getByRole('button', { name: 'Share' }));
    const toast = await within(notifications()).findByText('Shared Project_1');
    expect(fake.calls).toContain('PUT user/u-jordan view');
    expect(
      toast.closest('[data-slot="toast"]') ?? notifications(),
    ).toHaveTextContent('jordan.lee can now view this project.');
    await within(dialog).findByText('jordan.lee');

    // Undo takes the share away again: there was none before.
    await user.click(
      within(notifications()).getByRole('button', { name: 'Undo' }),
    );
    await waitFor(() => expect(fake.calls).toContain('DELETE user/u-jordan'));
    await waitFor(() =>
      expect(within(dialog).queryByText('jordan.lee')).not.toBeInTheDocument(),
    );
    // Each write answers the list after it: the dialog reads it no more.
    expect(fake.calls.filter((c) => c === 'GET access').length).toBe(reads);
  });

  it('gives Owner to a group, and Undo puts the old role back', async () => {
    const fake = fakeServer();
    const { dialog, user } = await openShare(fake);
    await user.click(
      await within(dialog).findByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    );
    const owner = await screen.findByRole('menuitemcheckbox', {
      name: /Owner/,
    });
    expect(owner).not.toHaveAttribute('aria-disabled', 'true');
    await user.click(owner);
    expect(
      await within(notifications()).findByText('Access updated'),
    ).toBeInTheDocument();
    expect(notifications()).toHaveTextContent(
      'team-jatic is now an owner of Project_1.',
    );
    expect(fake.calls).toContain('PUT group/g-team owner');
    // A change of owners reads the server project list again.
    await waitFor(() =>
      expect(fake.calls).toContain('POST server/projects/refresh'),
    );
    await user.keyboard('{Escape}');
    await user.click(
      within(notifications()).getByRole('button', { name: 'Undo' }),
    );
    await waitFor(() => expect(fake.calls).toContain('PUT group/g-team view'));
  });

  it('removes access, with Undo', async () => {
    const fake = fakeServer();
    const { dialog, user } = await openShare(fake);
    await user.click(
      await within(dialog).findByRole('button', {
        name: 'Access for alex.kim: Can edit',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    expect(
      await within(notifications()).findByText('Access removed'),
    ).toBeInTheDocument();
    expect(notifications()).toHaveTextContent(
      'alex.kim can no longer open Project_1.',
    );
    await waitFor(() =>
      expect(within(dialog).queryByText('alex.kim')).not.toBeInTheDocument(),
    );
    await user.click(
      within(notifications()).getByRole('button', { name: 'Undo' }),
    );
    await waitFor(() => expect(fake.calls).toContain('PUT user/u-alex edit'));
    await within(dialog).findByText('alex.kim');
  });

  it('shows a forbidden refusal in the error map’s words, and what the server says now', async () => {
    const fake = fakeServer({
      refuse: () => {
        // Someone lowered the caller's role in between.
        fake.state.canManage = false;
        return refusal(409, 'forbidden');
      },
    });
    const { dialog, user } = await openShare(fake);
    await within(dialog).findByText('sam.garcia (you)');
    await user.type(
      within(dialog).getByLabelText('Add people or groups'),
      'jor',
    );
    await user.click(await screen.findByRole('option', { name: 'jordan.lee' }));
    const reads = fake.calls.filter((c) => c === 'GET access').length;
    await user.click(within(dialog).getByRole('button', { name: 'Share' }));
    // The list is read again, and it is now read-only.
    expect(
      await within(dialog).findByText(
        'Only owners and server admins can change who has access.',
      ),
    ).toBeInTheDocument();
    expect(fake.calls.filter((c) => c === 'GET access').length).toBe(reads + 1);
    expect(
      within(dialog).queryByLabelText('Add people or groups'),
    ).not.toBeInTheDocument();
    expect(
      within(notifications()).queryByText(/Shared/),
    ).not.toBeInTheDocument();
    expect(within(dialog).queryByText('jordan.lee')).not.toBeInTheDocument();
  });

  it('shows the refusal under the field while the caller can still manage', async () => {
    const fake = fakeServer({ refuse: () => refusal(409, 'forbidden') });
    const { dialog, user } = await openShare(fake);
    await within(dialog).findByText('sam.garcia (you)');
    await user.type(
      within(dialog).getByLabelText('Add people or groups'),
      'jor',
    );
    await user.click(await screen.findByRole('option', { name: 'jordan.lee' }));
    await user.click(within(dialog).getByRole('button', { name: 'Share' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      ERROR_TEXT.forbidden,
    );
    expect(
      within(notifications()).queryByText(/Shared/),
    ).not.toBeInTheDocument();
  });

  it('refuses lowering the last owner in the error map’s words', async () => {
    // Two owners on screen; on the server alex.kim stopped being one.
    const fake = fakeServer({
      shares: [SAM, { ...ALEX, role: 'owner' }],
      refuse: () => {
        fake.state.shares = fake.state.shares.map((s) =>
          s.id === 'u-alex' ? { ...s, role: 'edit' } : s,
        );
        return refusal(409, 'last_owner');
      },
    });
    const { dialog, user } = await openShare(fake);
    await user.click(
      await within(dialog).findByRole('button', {
        name: 'Access for sam.garcia: Owner',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /Can edit/ }),
    );
    const row = rowOf(dialog, 'sam.garcia');
    expect(await within(row).findByRole('alert')).toHaveTextContent(
      ERROR_TEXT.last_owner,
    );
    expect(fake.calls).toContain('PUT user/u-sam edit');
    expect(within(notifications()).queryByText('Access updated')).toBeNull();
    // The list was read again: sam.garcia is the last owner, with no menu.
    await waitFor(() =>
      expect(
        within(rowOf(dialog, 'sam.garcia')).queryByRole('button'),
      ).toBeNull(),
    );
  });

  it('says nothing changed when the subject already had the role', async () => {
    const fake = fakeServer();
    const { dialog, user } = await openShare(fake);
    // The search shows jordan.lee; meanwhile someone gave them Can view.
    await within(dialog).findByText('sam.garcia (you)');
    await user.type(
      within(dialog).getByLabelText('Add people or groups'),
      'jor',
    );
    await user.click(await screen.findByRole('option', { name: 'jordan.lee' }));
    fake.state.shares.push({
      kind: 'user',
      id: 'u-jordan',
      name: 'jordan.lee',
      role: 'view',
    });
    await user.click(within(dialog).getByRole('button', { name: 'Share' }));
    expect(
      await within(notifications()).findByText('Nothing changed'),
    ).toBeInTheDocument();
    expect(notifications()).toHaveTextContent(
      'jordan.lee already had this role.',
    );
    expect(
      within(notifications()).queryByRole('button', { name: 'Undo' }),
    ).not.toBeInTheDocument();
  });

  it('shows a read-only list to someone who cannot manage, who may remove only their own access', async () => {
    const fake = fakeServer({
      canManage: false,
      shares: [{ ...ALEX, role: 'owner' }, { ...SAM, role: 'view' }, TEAM],
    });
    const { dialog, user } = await openShare(fake);
    await within(dialog).findByText('sam.garcia (you)');
    expect(
      within(dialog).getByText(
        'Only owners and server admins can change who has access.',
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).queryByLabelText('Add people or groups'),
    ).not.toBeInTheDocument();
    expect(
      within(rowOf(dialog, 'team-jatic')).queryByRole('button'),
    ).toBeNull();
    expect(within(rowOf(dialog, 'alex.kim')).queryByRole('button')).toBeNull();
    await user.click(
      within(rowOf(dialog, 'sam.garcia')).getByRole('button', {
        name: 'Access for sam.garcia: Can view',
      }),
    );
    const menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Remove access']);
    expect(within(menu).queryAllByRole('menuitemcheckbox')).toEqual([]);
  });

  it('closes when you remove your own access, with no Undo, and refreshes the link', async () => {
    const fake = fakeServer({
      canManage: false,
      lockOutWhenMine: true,
      shares: [
        { ...ALEX, role: 'owner' },
        { ...SAM, role: 'view' },
      ],
    });
    const { dialog, user } = await openShare(fake);
    await user.click(
      await within(dialog).findByRole('button', {
        name: 'Access for sam.garcia: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(
      await within(notifications()).findByText(
        'You can no longer open Project_1.',
      ),
    ).toBeInTheDocument();
    expect(
      within(notifications()).queryByRole('button', { name: 'Undo' }),
    ).not.toBeInTheDocument();
    expect(fake.calls).toContain('DELETE user/u-sam');
    await waitFor(() => expect(fake.calls).toContain('POST sync/refresh'));
    // The answer said so (no list): the dialog asked for none, and got no
    // refusal.
    expect(
      fake.calls.slice(fake.calls.indexOf('DELETE user/u-sam')),
    ).not.toContain('GET access');
  });

  it('says why the list could not be read, and reads it again', async () => {
    const fake = fakeServer();
    let fail = true;
    const { user } = renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/access'), () =>
        fail
          ? refusal(502, 'server_unreachable')
          : HttpResponse.json({
              server_project_id: 'sp-1',
              role: 'owner',
              can_manage: true,
              shares: [],
            }),
      ),
      ...fake.handlers,
    ]);
    await screen.findByRole(
      'heading',
      { level: 1, name: 'Project_1' },
      { timeout: 5000 },
    );
    const share = screen.getByRole('button', { name: 'Share' });
    await waitFor(() => expect(share).toBeEnabled());
    await user.click(share);
    const dialog = await screen.findByRole('dialog', {
      name: 'Share Project_1',
    });
    expect(
      await within(dialog).findByText('Couldn’t load who has access'),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(ERROR_TEXT.server_unreachable);
    // Nothing can be changed before the server has answered.
    expect(
      within(dialog).queryByLabelText('Add people or groups'),
    ).not.toBeInTheDocument();
    fail = false;
    await user.click(within(dialog).getByRole('button', { name: 'Try again' }));
    expect(
      await within(dialog).findByLabelText('Add people or groups'),
    ).toBeInTheDocument();
  });

  it('shows a failed search in the error map’s words', async () => {
    const fake = fakeServer();
    const { dialog, user } = await openShare(fake);
    server.use(
      http.get(api('/server/users'), () => refusal(502, 'server_unreachable')),
    );
    await within(dialog).findByText('sam.garcia (you)');
    await user.type(
      within(dialog).getByLabelText('Add people or groups'),
      'zz',
    );
    expect(
      await screen.findByText(ERROR_TEXT.server_unreachable),
    ).toBeInTheDocument();
  });
});

describe('Share on the project page', () => {
  it('is disabled with the reason while the server is unreachable', async () => {
    const fake = fakeServer({
      serverConnection: {
        ...connection,
        unreachable_since: '2026-12-15T10:00:00Z',
      },
    });
    const { user } = renderApp('/projects/p-1', fake.handlers);
    await screen.findByRole(
      'heading',
      { level: 1, name: 'Project_1' },
      { timeout: 5000 },
    );
    const share = screen.getByRole('button', { name: 'Share' });
    await waitFor(() =>
      expect(share.parentElement).toHaveAttribute('tabindex', '0'),
    );
    expect(share).toBeDisabled();
    await user.hover(share.parentElement as HTMLElement);
    expect(
      await screen.findByText(
        'The server isn’t answering. Check your network, then try again.',
      ),
    ).toBeInTheDocument();
  });

  it('is disabled with the reason when access was removed', async () => {
    const fake = fakeServer({ status: 'denied' });
    const { user } = renderApp('/projects/p-1', fake.handlers);
    await screen.findByRole(
      'heading',
      { level: 1, name: 'Project_1' },
      { timeout: 5000 },
    );
    const share = screen.getByRole('button', { name: 'Share' });
    await waitFor(() =>
      expect(share.parentElement).toHaveAttribute('tabindex', '0'),
    );
    expect(share).toBeDisabled();
    await user.hover(share.parentElement as HTMLElement);
    expect(
      await screen.findByText(ERROR_TEXT.server_denied),
    ).toBeInTheDocument();
  });

  it('is disabled with the reason when the server project was deleted', async () => {
    const fake = fakeServer({ status: 'gone' });
    const { user } = renderApp('/projects/p-1', fake.handlers);
    await screen.findByRole(
      'heading',
      { level: 1, name: 'Project_1' },
      { timeout: 5000 },
    );
    const share = screen.getByRole('button', { name: 'Share' });
    await waitFor(() =>
      expect(share.parentElement).toHaveAttribute('tabindex', '0'),
    );
    await user.hover(share.parentElement as HTMLElement);
    expect(
      await screen.findByText(ERROR_TEXT.server_project_gone),
    ).toBeInTheDocument();
  });

  it('gives focus back to Share when the dialog closes', async () => {
    const fake = fakeServer();
    const { dialog, user } = await openShare(fake);
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(screen.getByRole('button', { name: 'Share' })).toHaveFocus();
  });
});
