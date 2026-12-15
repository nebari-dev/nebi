import { screen, waitFor, within } from '@testing-library/react';
import { type HttpHandler, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { setSession } from '@/auth/session';
import { FakeServer, type FakeShare } from '@/test/fakeServer';
import { server } from '@/test/msw';
import { expectAddress, openApp, signInAsDummy } from '@/test/render';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const api = () => `${window.location.origin}/api/v1`;
// The dialogs of the list, not the toasts (each toast is a dialog too).
const DIALOG = /^(Share|Delete) /;

const owner = (name: string): FakeShare => ({
  kind: 'user',
  name,
  role: 'owner',
});

/** The server of the prototype's list, seen by sam.garcia. */
function prototypeServer(
  options: ConstructorParameters<typeof FakeServer>[0] = {},
) {
  const fake = new FakeServer(options);
  const now = Date.now();
  fake.addProject({
    name: 'jatic-cosmos',
    description: 'Added torchvision 0.20',
    pushedBy: 'priya.shah',
    pushedAt: new Date(now - DAY - HOUR),
    versionCount: 4,
    shares: [
      owner('priya.shah'),
      owner('jordan.lee'),
      owner('alex.kim'),
      { kind: 'group', name: 'team-jatic', role: 'owner' },
      { kind: 'user', name: 'sam.garcia', role: 'view' },
    ],
  });
  fake.addProject({
    name: 'ml-baseline',
    description: 'Pinned numpy below 2.1',
    pushedBy: 'alex.kim',
    pushedAt: new Date(now - 2 * HOUR),
    shares: [
      owner('alex.kim'),
      { kind: 'user', name: 'sam.garcia', role: 'edit' },
    ],
  });
  fake.addProject({
    name: 'nebi-chat',
    description: 'Bumped Python to 3.12',
    pushedBy: 'sam.garcia',
    pushedAt: new Date(now - 3 * DAY),
    versionCount: 3,
    shares: [owner('sam.garcia')],
  });
  fake.addProject({
    name: 'oci-test',
    pushedBy: 'jordan.lee',
    pushedAt: new Date(now - 5 * DAY),
    shares: [
      owner('jordan.lee'),
      { kind: 'group', name: 'data', role: 'view' },
    ],
  });
  fake.addProject({
    name: 'private-thing',
    description: 'Not shared',
    shares: [owner('morgan.ellis')],
  });
  return fake;
}

/**
 * Opens the list signed in as username in groups. handlers answer before
 * the fake server's.
 */
async function openList(
  fake: FakeServer,
  username = 'sam.garcia',
  groups = 'data',
  handlers: HttpHandler[] = [],
) {
  const opened = openApp(fake, '/projects');
  server.use(...handlers);
  await signInAsDummy(opened.user, username, groups);
  await expectAddress('/projects');
  return opened;
}

/** The project names of the table's rows, top to bottom. */
function rowNames(): string[] {
  const table = screen.getByRole('table');
  return within(table)
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0].textContent ?? '');
}

function rowOf(name: string): HTMLElement {
  const cell = screen.getByRole('cell', { name });
  const row = cell.closest('tr');
  if (!row) throw new Error(`no row for ${name}`);
  return row;
}

describe('the project list', () => {
  it('shows what the caller can view, as the prototype lays it out', async () => {
    const fake = prototypeServer();
    await openList(fake);

    expect(
      await screen.findByRole('cell', { name: 'jatic-cosmos' }),
    ).toBeInTheDocument();
    // Shared with sam.garcia directly, or through the group data; not the
    // project nobody shared.
    expect(rowNames()).toEqual([
      'jatic-cosmos',
      'ml-baseline',
      'nebi-chat',
      'oci-test',
    ]);
    expect(
      screen.getAllByRole('columnheader').map((h) => h.textContent),
    ).toEqual(['Project', 'Latest version', 'Owners', 'Actions']);
    expect(
      screen.getByRole('searchbox', { name: 'Search server projects' }),
    ).toHaveAttribute('placeholder', 'Search server projects');

    // Latest version: the description, then who pushed it and when.
    const chat = rowOf('nebi-chat');
    expect(chat).toHaveTextContent('Bumped Python to 3.12');
    expect(chat).toHaveTextContent('you · 3 days ago');
    expect(chat).toHaveTextContent('sam.garcia (you)');
    expect(rowOf('ml-baseline')).toHaveTextContent('alex.kim · 2 hours ago');
    expect(rowOf('jatic-cosmos')).toHaveTextContent('priya.shah · yesterday');
    // A version pushed without a description is named by its short ID.
    expect(rowOf('oci-test')).toHaveTextContent('Version (0000004)');
  });

  it('names two owners and puts the others behind +N, groups included', async () => {
    const fake = prototypeServer();
    const { user } = await openList(fake);

    const cosmos = await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const row = cosmos.closest('tr') as HTMLElement;
    // Users first, then groups, each by name.
    expect(row).toHaveTextContent('alex.kim, jordan.lee +2');
    const more = within(row).getByRole('button', { name: '+2' });
    await user.hover(more);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'priya.shah, team-jatic (group)',
    );
  });

  it('shows a group that owns a project as a group', async () => {
    const fake = new FakeServer();
    fake.addProject({
      name: 'team-owned',
      description: 'Only a group owns it',
      shares: [{ kind: 'group', name: 'data', role: 'owner' }],
    });
    const { user } = await openList(fake);
    expect(
      await screen.findByRole('cell', { name: 'data (group)' }),
    ).toBeInTheDocument();
    // A member of the owning group is an owner: delete is offered.
    await user.click(
      screen.getByRole('button', { name: 'More actions for team-owned' }),
    );
    expect(
      await screen.findByRole('menuitem', { name: 'Delete from server…' }),
    ).toBeInTheDocument();
  });

  it('lists every project for an admin', async () => {
    const fake = prototypeServer();
    await openList(fake, 'root', 'admin');
    await screen.findByRole('cell', { name: 'private-thing' });
    expect(rowNames()).toHaveLength(5);
  });

  it('reads every page of GET /projects', async () => {
    const fake = prototypeServer({ pageSize: 2 });
    await openList(fake, 'root', 'admin');
    await screen.findByRole('cell', { name: 'private-thing' });
    expect(rowNames()).toHaveLength(5);
    expect(fake.listRequests).toEqual([
      { limit: '500', cursor: null },
      { limit: '500', cursor: '2' },
      { limit: '500', cursor: '4' },
    ]);
  });

  it('says so when nothing is shared with the caller', async () => {
    const fake = prototypeServer();
    await openList(fake, 'newcomer', '');
    expect(
      await screen.findByRole('cell', {
        name: 'Nothing is shared with you on this server yet.',
      }),
    ).toHaveAttribute('colspan', '4');
  });
});

describe('search and sort', () => {
  it('narrows the list by name as the user types, with no request', async () => {
    const fake = prototypeServer();
    const { user } = await openList(fake);
    await screen.findByRole('cell', { name: 'nebi-chat' });
    const requests = fake.listRequests.length;

    const search = screen.getByRole('searchbox', {
      name: 'Search server projects',
    });
    await user.type(search, '  OCI ');
    expect(rowNames()).toEqual(['oci-test']);

    await user.clear(search);
    await user.type(search, 'zzz');
    expect(
      screen.getByRole('cell', { name: 'No server projects match “zzz”.' }),
    ).toHaveAttribute('colspan', '4');
    expect(fake.listRequests).toHaveLength(requests);
  });

  it('sorts by Project and by Latest version from the headers', async () => {
    const fake = prototypeServer();
    const { user } = await openList(fake);
    await screen.findByRole('cell', { name: 'nebi-chat' });

    const project = screen.getByRole('columnheader', { name: 'Project' });
    const latest = screen.getByRole('columnheader', { name: 'Latest version' });
    expect(project).toHaveAttribute('aria-sort', 'ascending');
    expect(latest).toHaveAttribute('aria-sort', 'none');
    expect(
      screen.getByRole('columnheader', { name: 'Owners' }),
    ).not.toHaveAttribute('aria-sort');

    await user.click(within(project).getByRole('button', { name: 'Project' }));
    expect(project).toHaveAttribute('aria-sort', 'descending');
    expect(rowNames()).toEqual([
      'oci-test',
      'nebi-chat',
      'ml-baseline',
      'jatic-cosmos',
    ]);

    await user.click(
      within(latest).getByRole('button', { name: 'Latest version' }),
    );
    expect(latest).toHaveAttribute('aria-sort', 'ascending');
    expect(project).toHaveAttribute('aria-sort', 'none');
    expect(rowNames()).toEqual([
      'ml-baseline',
      'jatic-cosmos',
      'nebi-chat',
      'oci-test',
    ]);

    await user.click(
      within(latest).getByRole('button', { name: 'Latest version' }),
    );
    expect(latest).toHaveAttribute('aria-sort', 'descending');
    expect(rowNames()).toEqual([
      'oci-test',
      'nebi-chat',
      'jatic-cosmos',
      'ml-baseline',
    ]);
  });

  it('keeps the search and the sort while the window is open, not after a reload', async () => {
    const fake = prototypeServer();
    const { user, view } = await openList(fake);
    await screen.findByRole('cell', { name: 'nebi-chat' });

    await user.type(
      screen.getByRole('searchbox', { name: 'Search server projects' }),
      'e',
    );
    await user.click(screen.getByRole('button', { name: 'Project' }));
    const before = rowNames();

    // Leave the list and come back.
    window.history.pushState(null, '', '/projects/elsewhere');
    window.dispatchEvent(new PopStateEvent('popstate'));
    await screen.findByRole('heading', { name: 'Page not found' });
    await user.click(screen.getByRole('link', { name: 'Server projects' }));
    await expectAddress('/projects');
    await screen.findByRole('cell', { name: 'nebi-chat' });
    expect(
      screen.getByRole('searchbox', { name: 'Search server projects' }),
    ).toHaveValue('e');
    expect(rowNames()).toEqual(before);

    // A reload starts over.
    view.unmount();
    setSession(null);
    await openList(fake);
    await screen.findByRole('cell', { name: 'nebi-chat' });
    expect(
      screen.getByRole('searchbox', { name: 'Search server projects' }),
    ).toHaveValue('');
    expect(
      screen.getByRole('columnheader', { name: 'Project' }),
    ).toHaveAttribute('aria-sort', 'ascending');
  });
});

describe('loading and failing', () => {
  it('shows skeleton rows, then the list', async () => {
    const fake = prototypeServer();
    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    await openList(fake, 'sam.garcia', 'data', [
      http.get(`${api()}/projects`, async () => {
        await held;
        return undefined;
      }),
    ]);
    expect(await screen.findByRole('table')).toHaveAttribute(
      'aria-busy',
      'true',
    );
    expect(screen.getByRole('status')).toHaveTextContent(
      'Loading server projects',
    );
    release();
    await screen.findByRole('cell', { name: 'nebi-chat' });
    expect(screen.getByRole('table')).not.toHaveAttribute('aria-busy');
  });

  it('says the load failed, and tries again', async () => {
    const fake = prototypeServer();
    // A 503 is retried twice before the page shows it: refuse all three.
    let failures = 0;
    const { user } = await openList(fake, 'sam.garcia', 'data', [
      http.get(`${api()}/projects`, () => {
        if (failures >= 3) return undefined;
        failures++;
        return HttpResponse.json(
          {
            error: { code: 'database_unavailable', message: 'x', details: {} },
          },
          { status: 503 },
        );
      }),
    ]);
    const alert = await screen.findByRole('alert', {}, { timeout: 10_000 });
    expect(alert).toHaveTextContent('Couldn’t load the server’s projects');
    expect(alert).toHaveTextContent(
      'The server is busy. Try again in a moment.',
    );
    expect(screen.queryByRole('table')).toBeNull();

    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await screen.findByRole('cell', { name: 'nebi-chat' });
    expect(screen.queryByRole('alert')).toBeNull();
  }, 20_000);

  it('keeps the rows while the list is fetched again', async () => {
    const fake = prototypeServer();
    const { queryClient } = await openList(fake);
    await screen.findByRole('cell', { name: 'nebi-chat' });

    let release: () => void = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get(`${api()}/projects`, async () => {
        await held;
        return undefined;
      }),
    );
    const refetch = queryClient.invalidateQueries({
      queryKey: ['projects', 'all'],
    });
    await waitFor(() =>
      expect(queryClient.isFetching({ queryKey: ['projects', 'all'] })).toBe(1),
    );
    expect(rowNames()).toHaveLength(4);
    expect(screen.getByRole('table')).not.toHaveAttribute('aria-busy');
    release();
    await refetch;
    expect(rowNames()).toHaveLength(4);
  });
});

describe('the row actions', () => {
  it('opens the share dialog from Share and from Manage access', async () => {
    const fake = prototypeServer();
    const { user } = await openList(fake);
    const row = rowOf(
      (await screen.findByRole('cell', { name: 'ml-baseline' })).textContent ??
        '',
    );
    const group = within(row).getByRole('group', {
      name: 'Actions for ml-baseline',
    });
    await user.click(within(group).getByRole('button', { name: 'Share' }));
    let dialog = await screen.findByRole('dialog', {
      name: 'Share ml-baseline',
    });
    await user.click(within(dialog).getByRole('button', { name: 'Done' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: DIALOG })).toBeNull(),
    );

    await user.click(
      within(group).getByRole('button', {
        name: 'More actions for ml-baseline',
      }),
    );
    await user.click(
      await screen.findByRole('menuitem', { name: 'Manage access' }),
    );
    dialog = await screen.findByRole('dialog', { name: 'Share ml-baseline' });
    expect(dialog).toBeInTheDocument();
  });

  it('works the menu from the keyboard', async () => {
    const fake = prototypeServer();
    const { user } = await openList(fake);
    await screen.findByRole('cell', { name: 'nebi-chat' });

    const trigger = screen.getByRole('button', {
      name: 'More actions for nebi-chat',
    });
    trigger.focus();
    await user.keyboard('{Enter}');
    const menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Manage access', 'Delete from server…']);
    await waitFor(() =>
      expect(
        within(menu).getByRole('menuitem', { name: 'Manage access' }),
      ).toHaveFocus(),
    );
    await user.keyboard('{ArrowDown}');
    expect(
      within(menu).getByRole('menuitem', { name: 'Delete from server…' }),
    ).toHaveFocus();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    expect(trigger).toHaveFocus();

    await user.keyboard('{Enter}');
    await screen.findByRole('menu');
    await user.keyboard('{ArrowDown}{Enter}');
    expect(
      await screen.findByRole('dialog', {
        name: 'Delete nebi-chat from the server?',
      }),
    ).toBeInTheDocument();
  });

  it('offers delete to owners only', async () => {
    const fake = prototypeServer();
    const { user } = await openList(fake);
    await screen.findByRole('cell', { name: 'ml-baseline' });
    // Can edit on ml-baseline, Can view on jatic-cosmos: no delete.
    for (const name of ['ml-baseline', 'jatic-cosmos']) {
      await user.click(
        screen.getByRole('button', { name: `More actions for ${name}` }),
      );
      const menu = await screen.findByRole('menu');
      expect(
        within(menu)
          .getAllByRole('menuitem')
          .map((item) => item.textContent),
      ).toEqual(['Manage access']);
      await user.keyboard('{Escape}');
      await waitFor(() => expect(screen.queryByRole('menu')).toBeNull());
    }
  });
});

describe('delete', () => {
  async function openDelete(
    fake: FakeServer,
    name: string,
    as = 'sam.garcia',
    groups = 'data',
  ) {
    const opened = await openList(fake, as, groups);
    await screen.findByRole('cell', { name });
    await opened.user.click(
      screen.getByRole('button', { name: `More actions for ${name}` }),
    );
    await opened.user.click(
      await screen.findByRole('menuitem', { name: 'Delete from server…' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: `Delete ${name} from the server?`,
    });
    return { ...opened, dialog };
  }

  it('asks for the name, deletes, and takes the row away', async () => {
    const fake = prototypeServer();
    const { user, dialog } = await openDelete(fake, 'nebi-chat');

    expect(dialog).toHaveTextContent(
      'Its 3 versions are deleted with it, for everyone, and can’t be recovered. Machines that imported it keep their copies.',
    );
    const confirm = within(dialog).getByRole('button', {
      name: 'Delete from server',
    });
    expect(confirm).toBeDisabled();
    const field = within(dialog).getByRole('textbox', {
      name: 'Type nebi-chat to confirm',
    });
    await user.type(field, 'nebi-cha');
    expect(confirm).toBeDisabled();
    await user.type(field, 't');
    expect(confirm).toBeEnabled();
    await user.click(confirm);

    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: DIALOG })).toBeNull(),
    );
    expect(fake.deleted).toHaveLength(1);
    await waitFor(() =>
      expect(screen.queryByRole('cell', { name: 'nebi-chat' })).toBeNull(),
    );
    expect(rowNames()).toEqual(['jatic-cosmos', 'ml-baseline', 'oci-test']);
    expect(await screen.findByText('Project deleted')).toBeInTheDocument();
    expect(
      screen.getByText('nebi-chat was deleted from the server.'),
    ).toBeInTheDocument();
  });

  it('says one version, and lets an admin delete any project', async () => {
    const fake = prototypeServer();
    const { user, dialog } = await openDelete(
      fake,
      'private-thing',
      'root',
      'admin',
    );
    expect(dialog).toHaveTextContent('Its 1 version is deleted with it');
    await user.type(within(dialog).getByRole('textbox'), 'private-thing');
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete from server' }),
    );
    await waitFor(() =>
      expect(screen.queryByRole('cell', { name: 'private-thing' })).toBeNull(),
    );
    expect(fake.projectNames).not.toContain('private-thing');
  });

  it('keeps the dialog open with the reason when the server refuses', async () => {
    const fake = prototypeServer();
    const { user, dialog } = await openDelete(fake, 'nebi-chat');
    server.use(
      http.delete(`${api()}/projects/:id`, () =>
        HttpResponse.json(
          { error: { code: 'forbidden', message: 'no', details: {} } },
          { status: 403 },
        ),
      ),
    );
    await user.type(within(dialog).getByRole('textbox'), 'nebi-chat');
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete from server' }),
    );
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'Only an owner of this project or a server admin can delete it from the server.',
    );
    expect(fake.deleted).toEqual([]);

    // A network failure says so, and the delete can be sent again.
    server.use(
      http.delete(`${api()}/projects/:id`, () => HttpResponse.error()),
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete from server' }),
    );
    await waitFor(() =>
      expect(within(dialog).getByRole('alert')).toHaveTextContent(
        'The server could not be reached. Check your network, then try again.',
      ),
    );
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: DIALOG })).toBeNull(),
    );
    expect(fake.deleted).toEqual([]);
    expect(screen.getByRole('cell', { name: 'nebi-chat' })).toBeInTheDocument();
  });

  it('closes and drops the row when the project is gone already', async () => {
    const fake = prototypeServer();
    const { user, dialog } = await openDelete(fake, 'nebi-chat');
    // Someone else deletes it while the dialog is open.
    fake.removeProject('nebi-chat');
    await user.type(within(dialog).getByRole('textbox'), 'nebi-chat');
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete from server' }),
    );
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: DIALOG })).toBeNull(),
    );
    expect(
      await screen.findByText('Project already deleted'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('nebi-chat is no longer on the server.'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('cell', { name: 'nebi-chat' })).toBeNull();
  });
});
