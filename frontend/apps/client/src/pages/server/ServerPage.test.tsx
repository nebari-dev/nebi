import { screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { useListState } from '@/store/listState';
import { api, refusal, renderApp } from '@/test/render';
import {
  connectedHandlers,
  localProjects,
  serverProjects,
  signedIn,
} from './testData';

/** The row whose Project cell starts with the name. */
const rowOf = (name: string) => {
  const row = screen
    .getAllByRole('row')
    .find(
      (r) =>
        within(r).queryAllByRole('cell')[0]?.querySelector('span')
          ?.textContent === name,
    );
  if (!row) throw new Error(`no row for ${name}`);
  return row;
};

const notifications = () =>
  screen.getByRole('region', { name: 'Notifications' });

const names = () =>
  screen
    .getAllByRole('row')
    .slice(1)
    .map((row) => within(row).getAllByRole('cell')[0]?.textContent);

describe('the Server page, not connected', () => {
  it('says so and offers to connect', async () => {
    const { user } = renderApp('/server');
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Server' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Not connected')).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'No server connected' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'Connect your team’s Nebi server to browse and import shared projects.',
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Connect server' }));
    expect(
      await screen.findByRole('dialog', { name: 'Connect server' }),
    ).toBeInTheDocument();
  });

  it('opens the connect dialog for /server?dialog=connect', async () => {
    renderApp('/server?dialog=connect');
    expect(
      await screen.findByRole('dialog', { name: 'Connect server' }),
    ).toBeInTheDocument();
  });

  it('shows the loading state, then a failure with Try again', async () => {
    let fail = true;
    const { user } = renderApp('/server', [
      http.get(api('/server'), async () => {
        await delay(50);
        if (fail) return refusal(500, 'internal_error');
        return HttpResponse.json({ connection: null, linked_projects: 0 });
      }),
    ]);
    expect(
      await screen.findByRole('status', {
        name: 'Loading the server connection',
      }),
    ).toBeInTheDocument();
    expect(
      await screen.findByText('Couldn’t load the server connection'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Something went wrong in Nebi. Try again.'),
    ).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(
      await screen.findByRole('heading', { name: 'No server connected' }),
    ).toBeInTheDocument();
  });
});

describe('the Server page, connected', () => {
  it('shows who and where, and the list with its columns', async () => {
    renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const facts = screen.getAllByRole('term').map((t) => t.textContent);
    expect(facts).toEqual(['Connected to', 'Signed in as', 'Last synced']);
    expect(screen.getAllByRole('definition').map((d) => d.textContent)).toEqual(
      ['nebi.openteams.ai', 'sam.garcia', '2 minutes ago'],
    );
    expect(
      screen.getByRole('button', { name: 'Disconnect' }),
    ).toBeInTheDocument();
    expect(
      screen.getAllByRole('columnheader').map((h) => h.textContent),
    ).toEqual(['Project', 'Latest version', 'Owners', 'Your role', 'Actions']);
    expect(names()).toEqual([
      'jatic-cosmos',
      'ml-baseline',
      'oci_registryOn this machine (1)',
      'Project_1On this machine (2)',
    ]);
    const jatic = rowOf('jatic-cosmos');
    expect(jatic).toHaveTextContent('Added torchvision 0.20');
    expect(jatic).toHaveTextContent('priya.shah · yesterday');
    expect(jatic).toHaveTextContent('priya.shah, jordan.lee +2');
    expect(jatic).toHaveTextContent('Can view');
    const oci = rowOf('oci_registry');
    expect(oci).toHaveTextContent('you · 5 days ago');
    expect(oci).toHaveTextContent('sam.garcia (you)');
    expect(oci).toHaveTextContent('Owner');
    expect(rowOf('ml-baseline')).toHaveTextContent('Can edit');
    // No banner while all is well.
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('names the other owners, groups included, in the +N tooltip', async () => {
    const { user } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.hover(within(rowOf('jatic-cosmos')).getByText('+2'));
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'alex.kim, ml-platform (group)',
    );
  });

  it('sorts by Project and by Latest version, and keeps the sort', async () => {
    const { user } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const project = screen.getByRole('columnheader', { name: 'Project' });
    expect(project).toHaveAttribute('aria-sort', 'ascending');
    await user.click(within(project).getByRole('button'));
    expect(project).toHaveAttribute('aria-sort', 'descending');
    expect(names()[0]).toBe('Project_1On this machine (2)');
    const latest = screen.getByRole('columnheader', {
      name: 'Latest version',
    });
    await user.click(within(latest).getByRole('button'));
    expect(latest).toHaveAttribute('aria-sort', 'ascending');
    // Ascending is the most recent first, as the prototype has it.
    expect(names()).toEqual([
      'ml-baseline',
      'jatic-cosmos',
      'Project_1On this machine (2)',
      'oci_registryOn this machine (1)',
    ]);
    expect(useListState.getState().serverProjects.sort).toEqual({
      column: 'latest',
      direction: 'asc',
    });
    useListState.getState().reset();
  });

  it('asks the API for the sort, and loads the next page at the end', async () => {
    const sorts: string[] = [];
    const many = Array.from({ length: 51 }, (_, i) => ({
      ...serverProjects[1],
      id: `sp-${i}`,
      name: `project-${String(i).padStart(2, '0')}`,
      local_projects: [],
    }));
    const { user } = renderApp('/server', [
      http.get(api('/server/projects'), ({ request }) => {
        sorts.push(new URL(request.url).searchParams.get('sort') ?? '');
        return undefined;
      }),
      ...connectedHandlers(signedIn, many),
    ]);
    await screen.findByRole('cell', { name: 'project-00' });
    // The first page holds 50; the 51st comes with the next.
    expect(names()).toHaveLength(50);
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await screen.findByRole('cell', { name: 'project-50' });
    expect(names()).toHaveLength(51);
    expect(
      screen.queryByRole('button', { name: 'Load more' }),
    ).not.toBeInTheDocument();
    // A sort reads the list again from the API, from its first page.
    const project = screen.getByRole('columnheader', { name: 'Project' });
    await user.click(within(project).getByRole('button'));
    await waitFor(() => expect(names()[0]).toBe('project-50'));
    expect(names()).toHaveLength(50);
    expect(sorts).toContain('name_asc');
    expect(sorts).toContain('name_desc');
    useListState.getState().reset();
  });

  it('searches with the API, and says when nothing matches', async () => {
    const searches: string[] = [];
    const handlers = connectedHandlers();
    const { user } = renderApp('/server', [
      http.get(api('/server/projects'), ({ request }) => {
        searches.push(new URL(request.url).searchParams.get('search') ?? '');
        return undefined;
      }),
      ...handlers,
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const search = screen.getByRole('searchbox', {
      name: 'Search server projects',
    });
    await user.type(search, 'ml');
    await waitFor(() => expect(names()).toEqual(['ml-baseline']));
    expect(searches).toContain('ml');
    await user.clear(search);
    await user.type(search, 'zzz');
    expect(
      await screen.findByText('No server projects match “zzz”.'),
    ).toBeInTheDocument();
    // The search stays while the window is open.
    expect(useListState.getState().serverProjects.search).toBe('zzz');
    useListState.getState().reset();
  });

  it('says when nothing is shared yet', async () => {
    renderApp('/server', connectedHandlers(signedIn, []));
    expect(
      await screen.findByText('Nothing is shared with you on this server yet.'),
    ).toBeInTheDocument();
  });

  it('refreshes the list: Syncing…, then the new time', async () => {
    let refreshed = false;
    const { user } = renderApp('/server', [
      http.post(api('/server/projects/refresh'), async () => {
        await delay(100);
        refreshed = true;
        return HttpResponse.json({
          projects: serverProjects,
          synced_at: new Date().toISOString(),
        });
      }),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      screen.getByRole('button', { name: 'Refresh the server’s project list' }),
    );
    expect(await screen.findByText('Syncing…')).toBeInTheDocument();
    await waitFor(() => expect(refreshed).toBe(true));
  });

  it('reports a refresh the server refused', async () => {
    const { user } = renderApp('/server', [
      http.post(api('/server/projects/refresh'), () =>
        refusal(502, 'unsupported_server'),
      ),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      screen.getByRole('button', { name: 'Refresh the server’s project list' }),
    );
    expect(
      await within(notifications()).findByText(
        'Couldn’t refresh the project list',
      ),
    ).toBeInTheDocument();
    expect(
      within(notifications()).getByText(
        'The server answered, but it isn’t a Nebi server this app can use.',
      ),
    ).toBeInTheDocument();
  });

  it('reads a list that was never read from the server, once', async () => {
    let refreshes = 0;
    renderApp('/server', [
      http.get(api('/server/projects'), () =>
        HttpResponse.json({ projects: [], synced_at: null }),
      ),
      http.post(api('/server/projects/refresh'), () => {
        refreshes += 1;
        return HttpResponse.json({
          projects: serverProjects,
          synced_at: new Date().toISOString(),
        });
      }),
      ...connectedHandlers({ ...signedIn, projects_synced_at: undefined }),
    ]);
    expect(
      await screen.findByRole('status', {
        name: 'Loading the server’s projects',
      }),
    ).toBeInTheDocument();
    await waitFor(() => expect(refreshes).toBe(1));
  });

  it('shows a first read that failed, with Try again', async () => {
    renderApp('/server', [
      http.get(api('/server/projects'), () =>
        HttpResponse.json({ projects: [], synced_at: null }),
      ),
      http.post(api('/server/projects/refresh'), () =>
        refusal(500, 'secret_store_unavailable'),
      ),
      ...connectedHandlers({ ...signedIn, projects_synced_at: undefined }),
    ]);
    expect(
      await screen.findByText('Couldn’t load the server’s projects'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Nebi couldn’t read or write its stored secrets.'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Try again' }),
    ).toBeInTheDocument();
  });

  it('shows a failed list with Try again', async () => {
    renderApp('/server', [
      http.get(api('/server/projects'), () => refusal(409, 'not_connected')),
      ...connectedHandlers(),
    ]);
    expect(
      await screen.findByText('Couldn’t load the server’s projects'),
    ).toBeInTheDocument();
    expect(screen.getByText('Connect to a server first.')).toBeInTheDocument();
  });
});

describe('the row actions', () => {
  it('imports and installs a project not on this machine', async () => {
    const { user } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'ml-baseline' });
    const group = within(rowOf('ml-baseline')).getByRole('group', {
      name: 'Actions for ml-baseline',
    });
    await user.click(
      within(group).getByRole('button', { name: 'Import and install' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Import and install this project?',
    });
    expect(within(dialog).getByLabelText('Project name')).toHaveValue(
      'ml-baseline',
    );
  });

  it('opens the one copy on this machine', async () => {
    const { user, router } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      within(rowOf('oci_registry')).getByRole('link', {
        name: 'Open project',
      }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/local-oci'),
    );
  });

  it('lets the user pick one of two copies', async () => {
    const { user, router } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      within(rowOf('Project_1')).getByRole('button', { name: 'Open project' }),
    );
    const menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Project_1', 'Project_1_copy']);
    await user.click(
      within(menu).getByRole('menuitem', { name: 'Project_1_copy' }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/local-p1-copy'),
    );
  });

  it('has Import and Manage access for Can edit', async () => {
    const { user } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'ml-baseline' });
    await user.click(
      screen.getByRole('button', { name: 'More actions for ml-baseline' }),
    );
    const menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Import', 'Manage access']);
    await user.click(within(menu).getByRole('menuitem', { name: 'Import' }));
    expect(
      await screen.findByRole('dialog', { name: 'Import this project?' }),
    ).toBeInTheDocument();
  });

  it('has Import another copy for a project on this machine', async () => {
    const { user } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      screen.getByRole('button', { name: 'More actions for oci_registry' }),
    );
    const menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Import another copy', 'Manage access']);
    await user.click(
      within(menu).getByRole('menuitem', { name: 'Import another copy' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Import another copy of this project?',
    });
    expect(within(dialog).getByLabelText('Project name')).toHaveValue(
      'oci_registry-2',
    );
  });

  it('has only Import for Can view', async () => {
    const { user } = renderApp('/server', connectedHandlers());
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(
      screen.getByRole('button', { name: 'More actions for jatic-cosmos' }),
    );
    const menu = await screen.findByRole('menu');
    expect(
      within(menu)
        .getAllByRole('menuitem')
        .map((item) => item.textContent),
    ).toEqual(['Import']);
  });

  it('shows an import it started on the row before the server’s list names the copy (c28)', async () => {
    let local = localProjects;
    let job = {
      id: 'job-import',
      type: 'server_import',
      status: 'running',
      project_id: 'local-ml',
      project_name: 'ml-baseline',
    };
    let imports = 0;
    const { user } = renderApp('/server', [
      http.get(api('/projects'), () => HttpResponse.json({ projects: local })),
      http.get(api('/projects/validate-name'), ({ request }) =>
        HttpResponse.json({
          name: new URL(request.url).searchParams.get('name'),
        }),
      ),
      http.get(api('/projects/default-path'), () =>
        HttpResponse.json({ path: '/home/sam/nebi/ml-baseline' }),
      ),
      http.get(api('/server/projects/:id'), ({ params }) =>
        HttpResponse.json({ id: params.id }),
      ),
      http.post(api('/projects/import-from-server'), () => {
        imports += 1;
        // The project is listed at once, being created; the server's list
        // names it only once the import has linked it.
        local = [
          ...localProjects,
          { id: 'local-ml', name: 'ml-baseline', state: 'creating' },
        ];
        return HttpResponse.json(
          {
            project: { id: 'local-ml', name: 'ml-baseline', state: 'creating' },
            job,
          },
          { status: 202 },
        );
      }),
      http.get(api('/jobs/job-import'), () => HttpResponse.json(job)),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const group = () =>
      within(rowOf('ml-baseline')).getByRole('group', {
        name: 'Actions for ml-baseline',
      });
    await user.click(
      within(group()).getByRole('button', { name: 'Import and install' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Import and install this project?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Import and install' }),
    );
    await waitFor(() => expect(dialog).not.toBeInTheDocument());

    // Importing: the row cannot start a second import.
    expect(
      await within(group()).findByRole('button', { name: /Importing…/ }),
    ).toBeDisabled();
    expect(
      within(group()).getByRole('button', {
        name: 'More actions for ml-baseline',
      }),
    ).toBeDisabled();
    expect(
      within(group()).queryByRole('button', { name: 'Import and install' }),
    ).toBeNull();
    expect(rowOf('ml-baseline')).not.toHaveTextContent('On this machine');
    expect(imports).toBe(1);

    // Linked and installing: the copy is on this machine.
    local = [
      ...localProjects,
      { id: 'local-ml', name: 'ml-baseline', state: 'installing' },
    ];
    expect(
      await within(group()).findByRole(
        'button',
        { name: /Installing…/ },
        { timeout: 4000 },
      ),
    ).toBeDisabled();
    expect(rowOf('ml-baseline')).toHaveTextContent('On this machine (1)');

    // Done, while the server's list has not been read again: Open project.
    local = [
      ...localProjects,
      { id: 'local-ml', name: 'ml-baseline', state: 'installed' },
    ];
    job = { ...job, status: 'completed' };
    expect(
      await within(group()).findByRole(
        'link',
        { name: 'Open project' },
        { timeout: 4000 },
      ),
    ).toHaveAttribute('href', '/projects/local-ml');
    expect(rowOf('ml-baseline')).toHaveTextContent('On this machine (1)');
  }, 15000);

  it('shows the import in progress on the row', async () => {
    const importing = serverProjects.map((p) =>
      p.id === 'sp-ml'
        ? { ...p, local_projects: [{ id: 'local-ml', name: 'ml-baseline' }] }
        : p,
    );
    renderApp('/server', [
      http.get(api('/projects'), () =>
        HttpResponse.json({
          projects: [
            ...localProjects,
            { id: 'local-ml', name: 'ml-baseline', state: 'installing' },
          ],
        }),
      ),
      ...connectedHandlers(signedIn, importing),
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const row = rowOf('ml-baseline');
    expect(row).toHaveTextContent('On this machine (1)');
    expect(
      within(row).getByRole('button', { name: /Installing…/ }),
    ).toBeDisabled();
    expect(
      within(row).getByRole('button', { name: 'More actions for ml-baseline' }),
    ).toBeDisabled();
  });
});

describe('the Server page banner', () => {
  it('says the sign-in expired, disables imports with the reason, and signs in again', async () => {
    const { user } = renderApp('/server', [
      http.post(api('/server/probe'), () =>
        HttpResponse.json({ url: signedIn.url, auth: 'oidc' }),
      ),
      http.post(api('/server/sign-ins'), () =>
        HttpResponse.json(
          {
            id: 'si-1',
            user_code: 'WDJB-MJHT',
            verification_uri: 'https://id.example.com/device',
            expires_at: new Date(Date.now() + 600_000).toISOString(),
          },
          { status: 201 },
        ),
      ),
      http.get(api('/server/sign-ins/si-1'), () =>
        HttpResponse.json({ status: 'pending', connection: null }),
      ),
      http.delete(api('/server/sign-ins/si-1'), () =>
        HttpResponse.json(null, { status: 204 }),
      ),
      ...connectedHandlers({ ...signedIn, auth_expired: true }),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Sign-in expired');
    expect(banner).toHaveTextContent(
      'Nothing syncs with nebi.openteams.ai until you sign in again. Projects on this machine keep working.',
    );
    await screen.findByRole('cell', { name: 'ml-baseline' });
    expect(
      screen.getByRole('button', { name: 'Refresh the server’s project list' }),
    ).toBeDisabled();
    const importButton = within(rowOf('ml-baseline')).getByRole('button', {
      name: 'Import and install',
    });
    expect(importButton).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'More actions for ml-baseline' }),
    ).toBeDisabled();
    await user.hover(importButton.parentElement as HTMLElement);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Sign in again to import projects.',
    );
    // Open project still works.
    expect(
      within(rowOf('oci_registry')).getByRole('link', {
        name: 'Open project',
      }),
    ).toBeInTheDocument();
    await user.click(
      within(banner).getByRole('button', { name: 'Sign in again' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Sign in to nebi.openteams.ai',
    });
    expect(await within(dialog).findByText('WDJB-MJHT')).toBeInTheDocument();
  });

  it('says since when the server cannot be reached, and tries again', async () => {
    let verified = false;
    const since = new Date();
    since.setHours(10, 1, 0, 0);
    const { user } = renderApp('/server', [
      http.post(api('/server/verify'), async () => {
        verified = true;
        return refusal(502, 'server_unreachable');
      }),
      ...connectedHandlers({
        ...signedIn,
        unreachable_since: since.toISOString(),
      }),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Can’t reach nebi.openteams.ai');
    expect(banner).toHaveTextContent(
      'It hasn’t answered since 10:01. Nothing syncs until it does. Projects on this machine keep working.',
    );
    await screen.findByRole('cell', { name: 'ml-baseline' });
    expect(
      within(rowOf('ml-baseline')).getByRole('button', {
        name: 'Import and install',
      }),
    ).toBeDisabled();
    await user.click(within(banner).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(verified).toBe(true));
  });
});

describe('disconnect', () => {
  it('asks, disconnects and says what happens to the projects', async () => {
    let connected = true;
    const { user } = renderApp('/server', [
      http.get(api('/server'), () =>
        HttpResponse.json({
          connection: connected ? signedIn : null,
          linked_projects: connected ? 3 : 0,
        }),
      ),
      http.delete(api('/server'), () => {
        connected = false;
        return new HttpResponse(null, { status: 204 });
      }),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    const opener = screen.getByRole('button', { name: 'Disconnect' });
    await user.click(opener);
    const dialog = await screen.findByRole('dialog', {
      name: 'Disconnect from nebi.openteams.ai?',
    });
    expect(dialog).toHaveTextContent(
      'Imported projects stay on this machine and keep working. They stop syncing until you connect again.',
    );
    // Cancel returns focus to the button that opened it.
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(opener).toHaveFocus());
    await user.click(opener);
    await user.click(
      within(
        await screen.findByRole('dialog', {
          name: 'Disconnect from nebi.openteams.ai?',
        }),
      ).getByRole('button', { name: 'Disconnect' }),
    );
    expect(
      await within(notifications()).findByText(
        'Disconnected from nebi.openteams.ai',
      ),
    ).toBeInTheDocument();
    expect(
      within(notifications()).getByText(
        'Imported projects stay on this machine and keep working.',
      ),
    ).toBeInTheDocument();
    expect(
      await screen.findByRole('heading', { name: 'No server connected' }),
    ).toBeInTheDocument();
  });

  it('shows a disconnect that failed in the dialog', async () => {
    const { user } = renderApp('/server', [
      http.delete(api('/server'), () =>
        refusal(500, 'secret_store_unavailable'),
      ),
      ...connectedHandlers(),
    ]);
    await screen.findByRole('cell', { name: 'jatic-cosmos' });
    await user.click(screen.getByRole('button', { name: 'Disconnect' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Disconnect from nebi.openteams.ai?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Disconnect' }),
    );
    expect(
      await within(dialog).findByText(
        'Nebi couldn’t read or write its stored secrets.',
      ),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('Couldn’t disconnect')).toBeInTheDocument();
  });
});
