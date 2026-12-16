// The share dialog of the server UI against the fake server: every flow of
// https://github.com/nebari-dev/nebi/issues/742 part 6, and every refusal.
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { FakeServer, type FakeShare } from '@/test/fakeServer';
import { server } from '@/test/msw';
import { expectAddress, openApp, signInAsDummy } from '@/test/render';

const api = () => `${window.location.origin}/api/v1`;

const share = (
  kind: FakeShare['kind'],
  name: string,
  role: FakeShare['role'],
): FakeShare => ({ kind, name, role });

/**
 * ml-baseline as in the prototype: alex.kim owns it, sam.garcia can edit,
 * team-jatic can view; and nebi-chat, which sam.garcia owns. jordan.lee,
 * joaquin.ruiz and team-jobs have signed in or been listed.
 */
function sharingServer() {
  const fake = new FakeServer();
  fake.addProject({
    name: 'ml-baseline',
    description: 'Pinned numpy below 2.1',
    pushedBy: 'alex.kim',
    shares: [
      share('user', 'alex.kim', 'owner'),
      share('user', 'sam.garcia', 'edit'),
      share('group', 'team-jatic', 'view'),
    ],
  });
  fake.addProject({
    name: 'nebi-chat',
    description: 'Bumped Python to 3.12',
    pushedBy: 'sam.garcia',
    shares: [
      share('user', 'sam.garcia', 'owner'),
      share('group', 'team-jatic', 'view'),
    ],
  });
  fake.addUser('jordan.lee');
  fake.addUser('joaquin.ruiz');
  fake.addGroup('team-jobs');
  return fake;
}

/** Opens the list as username, and waits for the row of project. */
async function openList(
  fake: FakeServer,
  username: string,
  project: string,
  groups = '',
) {
  const opened = openApp(fake, '/projects');
  await signInAsDummy(opened.user, username, groups);
  await expectAddress('/projects');
  await screen.findByRole('cell', { name: project });
  return opened;
}

/** A cell of the list, also while a dialog hides the page from the tree. */
function cell(name: string): HTMLElement | null {
  return screen.queryByRole('cell', { name, hidden: true });
}

function rowOf(name: string): HTMLElement {
  const row = cell(name)?.closest('tr');
  if (!row) throw new Error(`no row for ${name}`);
  return row;
}

/** Opens the list as username, then the share dialog of project. */
async function openShare(
  fake: FakeServer,
  username: string,
  project: string,
  groups = '',
) {
  const opened = await openList(fake, username, project, groups);
  await opened.user.click(
    within(rowOf(project)).getByRole('button', { name: 'Share' }),
  );
  const dialog = await screen.findByRole('dialog', {
    name: `Share ${project}`,
  });
  const list = await within(dialog).findByRole('list');
  await waitFor(() =>
    expect(within(list).getAllByRole('listitem')[0]).toHaveTextContent(/\w/),
  );
  return { ...opened, dialog };
}

function accessRows(dialog: HTMLElement): string[] {
  return within(within(dialog).getByRole('list'))
    .getAllByRole('listitem')
    .map((li) => li.textContent ?? '');
}

function accessRow(dialog: HTMLElement, name: string): HTMLElement {
  const found = within(within(dialog).getByRole('list'))
    .getAllByRole('listitem')
    .find((li) => li.textContent?.includes(name));
  if (!found) throw new Error(`no access row for ${name}`);
  return found;
}

function toast(title: string): HTMLElement {
  const region = screen.getByRole('region', { name: 'Notifications' });
  const found = within(region)
    .queryAllByRole('dialog', { hidden: true })
    .find((t) => t.textContent?.includes(title));
  if (!found) throw new Error(`no toast ${title}`);
  return found;
}

async function findToast(title: string): Promise<HTMLElement> {
  let found: HTMLElement | undefined;
  await waitFor(() => {
    found = toast(title);
  });
  return found as HTMLElement;
}

describe('sharing as an owner', () => {
  it('lists who has access with the caller’s row, and the last owner without a menu', async () => {
    const fake = sharingServer();
    const { dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    expect(dialog).toHaveAccessibleDescription(
      'People and groups you add can open this project on the server.',
    );
    expect(accessRows(dialog)).toEqual([
      'SGsam.garcia (you) Owner',
      'TJteam-jatic Group Can view',
    ]);
    expect(
      within(accessRow(dialog, 'sam.garcia')).queryByRole('button'),
    ).toBeNull();
  });

  it('gives a user a role, with the toast and Undo', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    await user.type(
      within(dialog).getByRole('combobox', { name: 'Add people or groups' }),
      'jo',
    );
    const options = await screen.findAllByRole('option');
    // Users first, then groups, each as the server orders them.
    expect(options.map((o) => o.textContent)).toEqual([
      'JRjoaquin.ruiz',
      'JLjordan.lee',
      'TJteam-jobs Group',
    ]);
    // One search, after the typing stopped.
    expect(fake.searches).toEqual(['users:jo', 'groups:jo']);
    await user.click(screen.getByRole('option', { name: /jordan\.lee/ }));
    await user.click(
      await within(dialog).findByRole('button', { name: 'Share' }),
    );
    const shared = await findToast('Shared nebi-chat');
    expect(shared).toHaveTextContent('jordan.lee can now view this project.');
    expect(fake.accessWrites).toEqual(['PUT user:jordan.lee view']);
    await waitFor(() =>
      expect(accessRows(dialog)).toEqual([
        'JLjordan.lee Can view',
        'SGsam.garcia (you) Owner',
        'TJteam-jatic Group Can view',
      ]),
    );

    await user.click(
      within(shared).getByRole('button', { name: 'Undo', hidden: true }),
    );
    await waitFor(() =>
      expect(fake.accessWrites).toEqual([
        'PUT user:jordan.lee view',
        'DELETE user:jordan.lee',
      ]),
    );
    await waitFor(() =>
      expect(accessRows(dialog)).toEqual([
        'SGsam.garcia (you) Owner',
        'TJteam-jatic Group Can view',
      ]),
    );
  });

  it('gives a group Owner, and the owners column says so', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    expect(rowOf('nebi-chat')).toHaveTextContent('sam.garcia (you)');
    await user.type(
      within(dialog).getByRole('combobox', { name: 'Add people or groups' }),
      'jobs',
    );
    await user.click(await screen.findByRole('option', { name: /team-jobs/ }));
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Role for who you add: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Owner/ }),
    );
    await user.keyboard('{Escape}');
    await user.click(
      await within(dialog).findByRole('button', { name: 'Share' }),
    );
    expect(await findToast('Shared nebi-chat')).toHaveTextContent(
      'team-jobs is now an owner of this project.',
    );
    expect(fake.accessWrites).toEqual(['PUT group:team-jobs owner']);
    // Two owners: the owners column lists both, and sam.garcia's own Owner
    // share can now be changed.
    await waitFor(() =>
      expect(
        within(rowOf('nebi-chat')).getAllByRole('cell', { hidden: true })[2],
      ).toHaveTextContent('sam.garcia (you), team-jobs (group)'),
    );
    expect(
      within(accessRow(dialog, 'sam.garcia')).getByRole('button', {
        name: 'Access for sam.garcia: Owner',
      }),
    ).toBeInTheDocument();
  });

  it('changes a role and removes a share, each with Undo', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Can edit/ }),
    );
    const updated = await findToast('Access updated');
    expect(updated).toHaveTextContent('team-jatic can now edit nebi-chat.');
    await user.keyboard('{Escape}');
    await within(dialog).findByRole('button', {
      name: 'Access for team-jatic: Can edit',
    });
    await user.click(
      within(updated).getByRole('button', { name: 'Undo', hidden: true }),
    );
    await within(dialog).findByRole('button', {
      name: 'Access for team-jatic: Can view',
    });
    expect(fake.sharesOf('nebi-chat')).toContain('group:team-jatic=view');

    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    const removed = await findToast('Access removed');
    expect(removed).toHaveTextContent(
      'team-jatic can no longer open nebi-chat.',
    );
    await waitFor(() =>
      expect(accessRows(dialog)).toEqual(['SGsam.garcia (you) Owner']),
    );
    await user.click(
      within(removed).getByRole('button', { name: 'Undo', hidden: true }),
    );
    await waitFor(() =>
      expect(accessRows(dialog)).toEqual([
        'SGsam.garcia (you) Owner',
        'TJteam-jatic Group Can view',
      ]),
    );
    expect(fake.accessWrites).toEqual([
      'PUT group:team-jatic edit',
      'PUT group:team-jatic view',
      'DELETE group:team-jatic',
      'PUT group:team-jatic view',
    ]);
  });

  it('hands a project over: gives Owner, then lowers its own', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Owner/ }),
    );
    await findToast('Access updated');
    await user.keyboard('{Escape}');
    await user.click(
      await within(dialog).findByRole('button', {
        name: 'Access for sam.garcia: Owner',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Can view/ }),
    );
    // The caller can no longer change access: the dialog turns read-only,
    // and the toast has no Undo.
    await waitFor(() =>
      expect(dialog).toHaveAccessibleDescription(
        'Only owners and server admins can change who has access.',
      ),
    );
    const updated = toast('Access updated');
    expect(updated).toHaveTextContent('sam.garcia can now view nebi-chat.');
    expect(
      within(updated).queryByRole('button', { name: 'Undo', hidden: true }),
    ).toBeNull();
    expect(
      within(dialog).queryByRole('combobox', { name: 'Add people or groups' }),
    ).toBeNull();
    // The group is the last owner now: no menu.
    expect(
      within(accessRow(dialog, 'team-jatic')).queryByRole('button'),
    ).toBeNull();
    expect(fake.sharesOf('nebi-chat')).toEqual([
      'group:team-jatic=owner',
      'user:sam.garcia=view',
    ]);
  });
});

describe('refusals', () => {
  it('shows last_owner on the row when another owner left in between', async () => {
    const fake = sharingServer();
    fake.setShare('nebi-chat', share('user', 'jordan.lee', 'owner'));
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    // jordan.lee removes their own Owner share while the dialog is open.
    fake.removeShare('nebi-chat', 'user', 'jordan.lee');
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for sam.garcia: Owner',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Can edit/ }),
    );
    expect(
      await within(accessRow(dialog, 'sam.garcia')).findByRole('alert'),
    ).toHaveTextContent(
      'A project needs at least one owner. Give Owner to someone else first.',
    );
    expect(fake.accessWrites).toEqual([]);
    // The list was read again: sam.garcia is the last owner, with no menu.
    await waitFor(() =>
      expect(
        within(accessRow(dialog, 'sam.garcia')).queryByRole('button'),
      ).toBeNull(),
    );
  });

  it('says so when the person picked is no longer on the server', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    server.use(
      http.put(`${api()}/projects/:id/access/:kind/:subject`, ({ params }) =>
        HttpResponse.json(
          {
            error: {
              code: 'not_found',
              message: 'no such user',
              details: { subject_kind: 'user', subject_id: params.subject },
            },
          },
          { status: 404 },
        ),
      ),
    );
    await user.type(
      within(dialog).getByRole('combobox', { name: 'Add people or groups' }),
      'jordan',
    );
    await user.click(
      await screen.findByRole('option', { name: /jordan\.lee/ }),
    );
    await user.click(
      await within(dialog).findByRole('button', { name: 'Share' }),
    );
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'jordan.lee is no longer on this server.',
    );
    // The dialog stays open with the pick.
    expect(
      within(dialog).getByRole('combobox', { name: 'Add people or groups' }),
    ).toHaveValue('jordan.lee');
  });

  it('turns read-only when the caller lost Owner in between', async () => {
    const fake = sharingServer();
    fake.setShare('ml-baseline', share('user', 'sam.garcia', 'owner'));
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'ml-baseline');
    fake.setShare('ml-baseline', share('user', 'sam.garcia', 'view'));
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    expect(
      await within(accessRow(dialog, 'team-jatic')).findByRole('alert'),
    ).toHaveTextContent(
      'Only owners and server admins can change who has access.',
    );
    await waitFor(() =>
      expect(dialog).toHaveAccessibleDescription(
        'Only owners and server admins can change who has access.',
      ),
    );
  });

  it('closes and drops the row when the project was deleted in between', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(fake, 'sam.garcia', 'nebi-chat');
    fake.removeProject('nebi-chat');
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for team-jatic: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Share nebi-chat' }),
      ).toBeNull(),
    );
    expect(
      (await findToast('Project no longer on the server')).textContent,
    ).toContain('nebi-chat was deleted from the server.');
    expect(cell('nebi-chat')).toBeNull();
  });

  it('closes and drops the row when it is no longer shared with the caller', async () => {
    const fake = sharingServer();
    const { user } = await openList(fake, 'sam.garcia', 'ml-baseline');
    fake.removeShare('ml-baseline', 'user', 'sam.garcia');
    await user.click(
      within(rowOf('ml-baseline')).getByRole('button', { name: 'Share' }),
    );
    expect((await findToast('No access')).textContent).toContain(
      'You no longer have access to ml-baseline.',
    );
    expect(
      screen.queryByRole('dialog', { name: 'Share ml-baseline' }),
    ).toBeNull();
    await waitFor(() => expect(cell('ml-baseline')).toBeNull());
  });

  it('says the list could not be read, and reads it again', async () => {
    const fake = sharingServer();
    let fail = true;
    const { user } = await openList(fake, 'sam.garcia', 'nebi-chat');
    // Ahead of the fake server's handlers, which openList installed.
    server.use(
      http.get(`${api()}/projects/:id/access`, () =>
        fail ? HttpResponse.error() : undefined,
      ),
    );
    await user.click(
      within(rowOf('nebi-chat')).getByRole('button', { name: 'Share' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Share nebi-chat',
    });
    expect(await within(dialog).findByRole('status')).toHaveTextContent(
      'Loading who has access',
    );
    // A network failure is tried twice more before it shows.
    expect(
      await within(dialog).findByText(
        'Couldn’t load who has access',
        {},
        { timeout: 8000 },
      ),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      'The server could not be reached. Check your network, then try again.',
    );
    fail = false;
    await user.click(within(dialog).getByRole('button', { name: 'Try again' }));
    await waitFor(() =>
      expect(accessRows(dialog)).toEqual([
        'SGsam.garcia (you) Owner',
        'TJteam-jatic Group Can view',
      ]),
    );
  });
});

describe('who may change access', () => {
  it('shows a Can view user the read-only list; removing their share takes the project from the list', async () => {
    const fake = sharingServer();
    fake.setShare('nebi-chat', share('user', 'jordan.lee', 'view'));
    const { user, dialog } = await openShare(fake, 'jordan.lee', 'nebi-chat');
    expect(dialog).toHaveAccessibleDescription(
      'Only owners and server admins can change who has access.',
    );
    expect(
      within(dialog).queryByRole('combobox', { name: 'Add people or groups' }),
    ).toBeNull();
    expect(accessRows(dialog)).toEqual([
      'JLjordan.lee (you) Can view',
      'SGsam.garcia Owner',
      'TJteam-jatic Group Can view',
    ]);
    expect(
      within(accessRow(dialog, 'team-jatic')).queryByRole('button'),
    ).toBeNull();

    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for jordan.lee: Can view',
      }),
    );
    const menu = await screen.findByRole('menu');
    expect(within(menu).queryByRole('menuitemcheckbox')).toBeNull();
    await user.click(
      within(menu).getByRole('menuitem', { name: 'Remove access' }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Share nebi-chat' }),
      ).toBeNull(),
    );
    const removed = await findToast('Access removed');
    expect(removed).toHaveTextContent('You can no longer open nebi-chat.');
    expect(
      within(removed).queryByRole('button', { name: 'Undo', hidden: true }),
    ).toBeNull();
    expect(cell('nebi-chat')).toBeNull();
    expect(fake.accessWrites).toEqual(['DELETE user:jordan.lee']);
  });

  it('keeps the project for a user whose group still has access', async () => {
    const fake = sharingServer();
    fake.setShare('nebi-chat', share('user', 'jordan.lee', 'view'));
    const { user, dialog } = await openShare(
      fake,
      'jordan.lee',
      'nebi-chat',
      'team-jatic',
    );
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for jordan.lee: Can view',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Remove access' }),
    );
    const removed = await findToast('Access removed');
    expect(removed).toHaveTextContent(
      'jordan.lee can no longer open nebi-chat.',
    );
    await waitFor(() =>
      expect(accessRows(dialog)).toEqual([
        'SGsam.garcia Owner',
        'TJteam-jatic Group Can view',
      ]),
    );
    expect(cell('nebi-chat')).toBeInTheDocument();
    // Focus moves to Done: there is no field for a viewer.
    await waitFor(() =>
      expect(
        within(dialog).getByRole('button', { name: 'Done' }),
      ).toHaveFocus(),
    );
  });

  it('lets an admin with no share change access', async () => {
    const fake = sharingServer();
    const { user, dialog } = await openShare(
      fake,
      'root',
      'ml-baseline',
      'admin',
    );
    expect(dialog).toHaveAccessibleDescription(
      'People and groups you add can open this project on the server.',
    );
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Access for sam.garcia: Can edit',
      }),
    );
    await user.click(
      await screen.findByRole('menuitemcheckbox', { name: /^Owner/ }),
    );
    expect(await findToast('Access updated')).toHaveTextContent(
      'sam.garcia is now an owner of ml-baseline.',
    );
    expect(fake.accessWrites).toEqual(['PUT user:sam.garcia owner']);
  });
});
