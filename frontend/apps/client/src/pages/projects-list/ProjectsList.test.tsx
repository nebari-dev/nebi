import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Job, ProjectSummary } from '@/api/types';
import { useListState } from '@/store/listState';
import { api, connection, refusal, renderApp } from '@/test/render';
import { EMPTY } from './ProjectRow';

const hex = (c: string) => c.repeat(64);

const version = (c: string, description: string, tags: string[] = []) => ({
  id: hex(c),
  description,
  tags,
  created_at: '2026-12-01T10:00:00Z',
});

// Loosely typed: the API's enums arrive as plain strings in tests.
function project(name: string, extra: Record<string, unknown> = {}) {
  return {
    id: `id-${name}`,
    name,
    path: `/home/me/nebi-projects/${name}`,
    state: 'not_installed',
    job_id: null,
    installed_version_id: null,
    last_installed_version_id: null,
    latest_version_id: hex('f'),
    installed_version: null,
    latest_version: version('f', 'Latest'),
    offer_install_latest: false,
    size_bytes: null,
    server_links: [],
    created_at: '2026-12-01T10:00:00Z',
    sync_state: 'not_linked',
    tag_conflict: false,
    ...extra,
  } as unknown as ProjectSummary;
}

const link = (name: string) => ({
  server_links: [
    {
      id: `link-${name}`,
      server_url: connection.url,
      server_project_id: `s-${name}`,
      server_project_name: name,
      status: 'ok',
      active: true,
    },
  ],
});

// The prototype's sample list, in API terms.
const churn = project('churn_model', {
  ...link('churn_model'),
  state: 'installed',
  installed_version: version('b', 'Swapped tensorflow for scikit-learn', [
    'stable',
  ]),
  installed_version_id: hex('b'),
  latest_version: version('a', 'Bumped pandas to 2.2', ['latest']),
  latest_version_id: hex('a'),
  offer_install_latest: true,
  size_bytes: 1_400_000_000,
  sync_state: 'diverged',
});
const forecasting = project('forecasting', {
  ...link('forecasting'),
  state: 'installed',
  installed_version: version('7', 'Added scipy for the new solver', ['latest']),
  installed_version_id: hex('7'),
  latest_version_id: hex('7'),
  size_bytes: 980_000_000,
  sync_state: 'in_sync',
});
const copy = project('Project_1_copy', { ...link('Project_1') });
const sandbox = project('sandbox', {
  state: 'install_failed',
  job_id: 'job-failed',
});
const all = [churn, forecasting, copy, sandbox];

function listing(projects: ProjectSummary[]) {
  return http.get(api('/projects'), () => HttpResponse.json({ projects }));
}

const connected = http.get(api('/server'), () =>
  HttpResponse.json({ connection, linked_projects: 3 }),
);

const runningJob = (id: string, type: string, projectId: string): Job =>
  ({
    id,
    type,
    status: 'running',
    project_id: projectId,
    project_name: projectId.replace('id-', ''),
  }) as Job;

// The project page is another part's: what it reads is answered so that
// opening a project from the list needs nothing more of these tests.
const projectPage = [
  http.get(api('/projects/:id'), () => HttpResponse.json(forecasting)),
  http.get(api('/projects/:id/*'), () => refusal(404, 'not_found')),
];

const jobs = http.get(api('/jobs/:id'), ({ params }) =>
  HttpResponse.json(runningJob(String(params.id), 'install', 'id-x')),
);

function bodyRows() {
  const [, body] = screen.getAllByRole('rowgroup');
  return within(body).getAllByRole('row');
}

function rowOf(name: string) {
  const row = screen.getByRole('link', { name }).closest('tr');
  if (!row) throw new Error(`no row for ${name}`);
  return row;
}

const namesInOrder = () =>
  bodyRows().map((row) => within(row).getAllByRole('cell')[0].textContent);

beforeEach(() => {
  useListState.getState().reset();
});

describe('the projects list: states', () => {
  it('shows the first load, then the table', async () => {
    renderApp('/projects', [listing(all)]);
    expect(
      await screen.findByRole('status', { name: 'Loading the projects' }),
    ).toBeInTheDocument();
    expect(await screen.findByRole('table')).toBeInTheDocument();
  });

  it('says why the list failed to load, and Try again loads it', async () => {
    let fail = true;
    const { user } = renderApp('/projects', [
      http.get(api('/projects'), () =>
        fail
          ? refusal(500, 'internal_error')
          : HttpResponse.json({ projects: all }),
      ),
    ]);
    expect(
      await screen.findByText('Couldn’t load the projects'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Something went wrong in Nebi. Try again.'),
    ).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(
      await screen.findByRole('link', { name: 'churn_model' }),
    ).toBeInTheDocument();
  });

  it('has no projects yet, not connected: the three calls to action and no search', async () => {
    renderApp('/projects');
    expect(
      await screen.findByRole('heading', { name: 'No projects yet' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'Create a project locally, or bring one in from your team’s server or a registry.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'New project' })).toHaveAttribute(
      'href',
      '/projects/new',
    );
    expect(
      screen.getByRole('link', { name: 'Connect to server' }),
    ).toHaveAttribute('href', '/server?dialog=connect');
    expect(
      screen.getByRole('link', { name: 'Add a registry' }),
    ).toHaveAttribute('href', '/registries');
    expect(
      screen.queryByRole('searchbox', { name: 'Search projects' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'More ways to create a project' }),
    ).not.toBeInTheDocument();
  });

  it('has no projects yet, connected: import from the server or a registry', async () => {
    renderApp('/projects', [connected]);
    expect(
      await screen.findByText(
        'Create one locally, or import one from your server or a registry.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Import from server' }),
    ).toHaveAttribute('href', '/server');
    // Part 6's slot: its button, which opens its dialog.
    expect(
      screen.getByRole('button', { name: 'Import from registry' }),
    ).toBeEnabled();
  });

  it('keeps the rows on screen while a background refetch fails', async () => {
    let fail = false;
    const { queryClient } = renderApp('/projects', [
      http.get(api('/projects'), () =>
        fail
          ? refusal(500, 'internal_error')
          : HttpResponse.json({ projects: all }),
      ),
    ]);
    await screen.findByRole('link', { name: 'churn_model' });
    fail = true;
    await act(() => queryClient.refetchQueries({ queryKey: ['projects'] }));
    expect(
      screen.getByRole('link', { name: 'churn_model' }),
    ).toBeInTheDocument();
    expect(
      screen.queryByText('Couldn’t load the projects'),
    ).not.toBeInTheDocument();
  });
});

describe('the projects list: rows', () => {
  it('has the six columns and each cell as the prototype has it', async () => {
    renderApp('/projects', [listing(all), connected]);
    await screen.findByRole('table');
    expect(
      screen
        .getAllByRole('columnheader')
        .map((th) => th.textContent)
        .slice(0, 6),
    ).toEqual([
      'Project name',
      'Installed version',
      'Environment',
      'Installed size',
      'Server project',
      'Server status',
    ]);

    const churnCells = within(rowOf('churn_model')).getAllByRole('cell');
    expect(churnCells[1]).toHaveTextContent(
      'Swapped tensorflow for scikit-learnstable',
    );
    expect(
      within(churnCells[2]).getByRole('button', { name: 'Install latest' }),
    ).toBeInTheDocument();
    expect(churnCells[3]).toHaveTextContent('1.4 GB');
    expect(churnCells[4]).toHaveTextContent('churn_model');
    expect(churnCells[5]).toHaveTextContent('Needs attention');

    const forecastingCells = within(rowOf('forecasting')).getAllByRole('cell');
    expect(
      within(forecastingCells[2]).getByRole('button', { name: 'Uninstall' }),
    ).toBeInTheDocument();
    expect(forecastingCells[3]).toHaveTextContent('980 MB');
    expect(forecastingCells[5]).toHaveTextContent('');

    // Imported from the server under another local name: the server's name.
    const copyCells = within(rowOf('Project_1_copy')).getAllByRole('cell');
    expect(copyCells[1]).toHaveTextContent(EMPTY);
    expect(
      within(copyCells[2]).getByRole('button', { name: 'Install' }),
    ).toBeInTheDocument();
    expect(copyCells[3]).toHaveTextContent(EMPTY);
    expect(copyCells[4]).toHaveTextContent('Project_1');

    const sandboxCells = within(rowOf('sandbox')).getAllByRole('cell');
    expect(
      within(sandboxCells[2]).getByRole('link', { name: 'Install failed' }),
    ).toHaveAttribute('href', '/jobs/job-failed');
    expect(
      within(sandboxCells[2]).getByRole('button', { name: 'Install' }),
    ).toBeInTheDocument();
    expect(sandboxCells[4]).toHaveTextContent(EMPTY);
  });

  it('says what Install latest installs and replaces, and why a row needs attention', async () => {
    const { user } = renderApp('/projects', [listing(all), connected]);
    await user.hover(
      await screen.findByRole('button', { name: 'Install latest' }),
    );
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Installs “Bumped pandas to 2.2” (aaaaaaa). Replaces “Swapped tensorflow for scikit-learn” (bbbbbbb) on disk.',
    );
    await user.unhover(screen.getByRole('button', { name: 'Install latest' }));
    await user.hover(screen.getByText('Needs attention'));
    await waitFor(() =>
      expect(screen.getByRole('tooltip')).toHaveTextContent(
        'Out of sync with churn_model on the server. Open the project to choose what to do with your unpushed versions.',
      ),
    );
  });

  it.each([
    ['installing', 'Installing…'],
    ['uninstalling', 'Uninstalling…'],
    ['creating', 'Creating…'],
  ])('shows a %s project’s running job, disabled', async (state, label) => {
    renderApp('/projects', [listing([project('busy', { state })])]);
    const cell = within(await screenRow('busy')).getAllByRole('cell')[2];
    expect(
      within(cell).getByRole('button', { name: new RegExp(label) }),
    ).toBeDisabled();
  });

  it('shows a project whose create failed, linked to its job, with no Install', async () => {
    renderApp('/projects', [
      listing([project('broken', { state: 'lock_failed', job_id: 'job-9' })]),
    ]);
    const cell = within(await screenRow('broken')).getAllByRole('cell')[2];
    expect(
      within(cell).getByRole('link', { name: 'Create failed' }),
    ).toHaveAttribute('href', '/jobs/job-9');
    expect(within(cell).queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows Install failed without a link once the job is forgotten', async () => {
    renderApp('/projects', [
      listing([project('old', { state: 'install_failed', job_id: null })]),
    ]);
    const cell = within(await screenRow('old')).getAllByRole('cell')[2];
    expect(within(cell).getByText('Install failed')).toBeInTheDocument();
    expect(within(cell).queryByRole('link')).not.toBeInTheDocument();
  });

  it('opens a project from its name and from a click on its row', async () => {
    const { user, router } = renderApp('/projects', [
      listing(all),
      ...projectPage,
    ]);
    await user.click(await screen.findByRole('link', { name: 'forecasting' }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/id-forecasting'),
    );
    await act(() => router.navigate('/projects'));
    const cells = within(await screenRow('sandbox')).getAllByRole('cell');
    await user.click(cells[3]);
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/id-sandbox'),
    );
  });

  it('offers the two ways to create from the split button', async () => {
    const { user } = renderApp('/projects', [listing(all)]);
    expect(
      await screen.findByRole('link', { name: 'New project' }),
    ).toHaveAttribute('href', '/projects/new');
    await user.click(
      screen.getByRole('button', { name: 'More ways to create a project' }),
    );
    expect(
      await screen.findByRole('menuitem', { name: 'Create from pixi.toml' }),
    ).toHaveAttribute('href', '/projects/new?mode=toml');
    expect(
      screen.getByRole('menuitem', { name: 'Create from GUI' }),
    ).toHaveAttribute('href', '/projects/new');
  });
});

async function screenRow(name: string) {
  await screen.findByRole('link', { name });
  return rowOf(name);
}

describe('the projects list: search and sort', () => {
  it('narrows the list as the user types, with no request, and says when nothing matches', async () => {
    let requests = 0;
    const { user } = renderApp('/projects', [
      http.get(api('/projects'), () => {
        requests += 1;
        return HttpResponse.json({ projects: all });
      }),
    ]);
    const search = await screen.findByRole('searchbox', {
      name: 'Search projects',
    });
    const before = requests;
    await user.type(search, '  PROJECT ');
    expect(namesInOrder()).toEqual(['Project_1_copy']);
    await user.clear(search);
    await user.type(search, 'zzz');
    expect(bodyRows()).toHaveLength(1);
    const cell = within(bodyRows()[0]).getByRole('cell');
    expect(cell).toHaveTextContent('No projects match “zzz”.');
    expect(cell).toHaveAttribute('colspan', '7');
    expect(requests).toBe(before);
  });

  it('opens by name ascending; a header click sorts, the next flips, and aria-sort says so', async () => {
    const { user } = renderApp('/projects', [listing(all)]);
    await screen.findByRole('table');
    const header = (name: string) => screen.getByRole('columnheader', { name });
    expect(header('Project name')).toHaveAttribute('aria-sort', 'ascending');
    expect(header('Installed size')).toHaveAttribute('aria-sort', 'none');
    expect(namesInOrder()).toEqual([
      'churn_model',
      'forecasting',
      'Project_1_copy',
      'sandbox',
    ]);

    await user.click(screen.getByRole('button', { name: 'Installed size' }));
    expect(header('Installed size')).toHaveAttribute('aria-sort', 'ascending');
    expect(header('Project name')).toHaveAttribute('aria-sort', 'none');
    expect(namesInOrder()).toEqual([
      'forecasting',
      'churn_model',
      'Project_1_copy',
      'sandbox',
    ]);

    await user.click(screen.getByRole('button', { name: 'Installed size' }));
    expect(header('Installed size')).toHaveAttribute('aria-sort', 'descending');
    // No size sorts last both ways; equal rows by name.
    expect(namesInOrder()).toEqual([
      'churn_model',
      'forecasting',
      'Project_1_copy',
      'sandbox',
    ]);

    await user.click(screen.getByRole('button', { name: 'Server status' }));
    expect(namesInOrder()[0]).toBe('churn_model');
    await user.click(screen.getByRole('button', { name: 'Environment' }));
    expect(namesInOrder()).toEqual([
      'churn_model',
      'forecasting',
      'Project_1_copy',
      'sandbox',
    ]);
  });

  it('keeps the search and the sort after opening a project and coming back', async () => {
    const { user, router } = renderApp('/projects', [
      listing(all),
      ...projectPage,
    ]);
    const search = await screen.findByRole('searchbox', {
      name: 'Search projects',
    });
    await user.type(search, 'c');
    await user.click(screen.getByRole('button', { name: 'Project name' }));
    const order = namesInOrder();
    expect(order).toEqual(['Project_1_copy', 'forecasting', 'churn_model']);
    await act(() => router.navigate('/projects/id-forecasting'));
    await act(() => router.navigate('/projects'));
    expect(
      await screen.findByRole('searchbox', { name: 'Search projects' }),
    ).toHaveValue('c');
    expect(namesInOrder()).toEqual(order);
    expect(
      screen.getByRole('columnheader', { name: 'Project name' }),
    ).toHaveAttribute('aria-sort', 'descending');
    // A reload starts the store again: the list opens as it first does.
    act(() => useListState.getState().reset());
    expect(
      screen.getByRole('searchbox', { name: 'Search projects' }),
    ).toHaveValue('');
    expect(namesInOrder()).toHaveLength(4);
  });

  it('keeps the query, the sort and the focus through a background refetch, and sorts again', async () => {
    let projects = all;
    const { user, queryClient } = renderApp('/projects', [
      http.get(api('/projects'), () => HttpResponse.json({ projects })),
    ]);
    await user.click(
      await screen.findByRole('button', { name: 'Installed size' }),
    );
    const search = screen.getByRole('searchbox', { name: 'Search projects' });
    await user.type(search, 'n');
    expect(namesInOrder()).toEqual(['forecasting', 'churn_model', 'sandbox']);
    // sandbox is installed now, with a size: it moves.
    projects = all.map((p) =>
      p.name === 'sandbox'
        ? {
            ...p,
            state: 'installed',
            installed_version: version('9', 'Fixed'),
            size_bytes: 1,
          }
        : p,
    );
    await act(() => queryClient.refetchQueries({ queryKey: ['projects'] }));
    await waitFor(() =>
      expect(namesInOrder()).toEqual(['sandbox', 'forecasting', 'churn_model']),
    );
    expect(search).toHaveFocus();
    expect(search).toHaveValue('n');
  });
});

describe('the projects list: install', () => {
  it('Install installs the default version and watches the job; the row follows', async () => {
    let body: unknown;
    let state = 'not_installed';
    const { user } = renderApp('/projects', [
      http.get(api('/projects'), () =>
        HttpResponse.json({ projects: [project('demo', { state })] }),
      ),
      http.post(api('/projects/id-demo/install'), async ({ request }) => {
        body = await request.json();
        state = 'installing';
        return HttpResponse.json(
          { job: runningJob('job-i', 'install', 'id-demo') },
          { status: 202 },
        );
      }),
      jobs,
    ]);
    await user.click(await screen.findByRole('button', { name: 'Install' }));
    expect(body).toEqual({});
    expect(
      await screen.findByRole('button', { name: /Installing…/ }),
    ).toBeDisabled();
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText('Installing demo…'),
    ).toBeInTheDocument();
  });

  it('Install latest installs the latest version', async () => {
    let body: unknown;
    const { user } = renderApp('/projects', [
      listing([churn]),
      http.post(
        api('/projects/id-churn_model/install'),
        async ({ request }) => {
          body = await request.json();
          return HttpResponse.json(
            { job: runningJob('job-l', 'install', 'id-churn_model') },
            { status: 202 },
          );
        },
      ),
      jobs,
    ]);
    await user.click(
      await screen.findByRole('button', { name: 'Install latest' }),
    );
    await waitFor(() => expect(body).toEqual({ version_id: hex('a') }));
  });

  it('keeps the installed version while Install latest runs, names the version in the toast, and leaves the other rows’ Install enabled', async () => {
    let installing = false;
    let finished = false;
    const job = {
      ...runningJob('job-k', 'install', 'id-churn_model'),
      version_id: hex('a'),
    };
    const { user } = renderApp('/projects', [
      http.get(api('/projects'), () =>
        HttpResponse.json({
          projects: [
            finished
              ? {
                  ...churn,
                  installed_version: version('a', 'Bumped pandas to 2.2', [
                    'latest',
                  ]),
                  offer_install_latest: false,
                }
              : installing
                ? {
                    ...churn,
                    state: 'installing',
                    job_id: 'job-k',
                    installed_version: null,
                    installed_version_id: null,
                  }
                : churn,
            project('demo'),
          ],
        }),
      ),
      http.post(api('/projects/id-churn_model/install'), () => {
        installing = true;
        return HttpResponse.json({ job }, { status: 202 });
      }),
      http.get(api('/jobs/job-k'), () =>
        HttpResponse.json(finished ? { ...job, status: 'completed' } : job),
      ),
    ]);
    await user.click(
      await screen.findByRole('button', { name: 'Install latest' }),
    );
    const cells = () => within(rowOf('churn_model')).getAllByRole('cell');
    await waitFor(() =>
      expect(
        within(cells()[2]).getByRole('button', { name: /Installing…/ }),
      ).toBeInTheDocument(),
    );
    // The API cleared installed_version; the row keeps the one it had, and
    // its size.
    expect(cells()[1]).toHaveTextContent('Swapped tensorflow for scikit-learn');
    expect(cells()[3]).toHaveTextContent('1.4 GB');
    // Another row's Install stays enabled (an open decision).
    expect(
      within(rowOf('demo')).getByRole('button', { name: 'Install' }),
    ).toBeEnabled();
    finished = true;
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText(
        '“Bumped pandas to 2.2” (aaaaaaa). Ready to use on this machine.',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
  });

  it('names the version Install installed, read when the job says which (x03)', async () => {
    const job = {
      ...runningJob('job-n', 'install', 'id-demo'),
      version_id: hex('3'),
    };
    let done = false;
    const { user } = renderApp('/projects', [
      listing([project('demo', { last_installed_version_id: hex('3') })]),
      http.post(api('/projects/id-demo/install'), () =>
        HttpResponse.json({ job }, { status: 202 }),
      ),
      http.get(api('/projects/id-demo/versions/:version'), ({ params }) =>
        HttpResponse.json(
          version(String(params.version)[0] ?? '', 'Older one'),
        ),
      ),
      http.get(api('/jobs/job-n'), () => {
        const answer = done ? { ...job, status: 'completed' } : job;
        done = true;
        return HttpResponse.json(answer);
      }),
    ]);
    await user.click(await screen.findByRole('button', { name: 'Install' }));
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText(
        '“Older one” (3333333). Ready to use on this machine.',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
  });

  it('shows no installed size for a project with nothing installed', async () => {
    renderApp('/projects', [listing([project('demo', { size_bytes: 6_200 })])]);
    await screen.findByRole('link', { name: 'demo' });
    const cells = within(rowOf('demo')).getAllByRole('cell');
    expect(cells[3]).toHaveTextContent(EMPTY);
  });

  it.each([
    ['project_busy', 409],
    ['working_copy_modified', 409],
    ['working_copy_missing', 409],
    ['no_versions', 409],
    ['project_retired', 409],
    ['version_server_only', 409],
    ['not_found', 404],
    ['invalid_body', 400],
    ['body_too_large', 413],
    ['forbidden_origin', 403],
    ['runner_closed', 503],
  ])('says why an install was refused: %s', async (code, status) => {
    const { user } = renderApp('/projects', [
      listing([project('demo')]),
      http.post(api('/projects/id-demo/install'), () =>
        refusal(status, code, 'raw message'),
      ),
    ]);
    await user.click(await screen.findByRole('button', { name: 'Install' }));
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText('Couldn’t install demo'),
    ).toBeInTheDocument();
    const { ERROR_TEXT } = await import('@/lib/errors');
    expect(
      within(notifications).getByText(ERROR_TEXT[code] as string),
    ).toBeInTheDocument();
  });
});

describe('the projects list: uninstall', () => {
  const versionDetail = http.get(
    api('/projects/id-forecasting/versions/:version'),
    () =>
      HttpResponse.json({
        ...version('7', 'Added scipy for the new solver', ['latest']),
        author: 'sam.garcia',
      }),
  );

  it('asks first, as the prototype does; Cancel changes nothing and returns focus', async () => {
    const { user } = renderApp('/projects', [
      listing([forecasting]),
      versionDetail,
    ]);
    const uninstall = await screen.findByRole('button', { name: 'Uninstall' });
    await user.click(uninstall);
    const dialog = await screen.findByRole('dialog', {
      name: 'Uninstall this version?',
    });
    expect(dialog).toHaveTextContent('Frees 980 MB on this machine.');
    expect(dialog).toHaveTextContent('Added scipy for the new solver');
    expect(
      await within(dialog).findByText(/sam\.garcia · /),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent('7777777');
    expect(dialog).toHaveTextContent(
      'The environment is removed from disk. The project and all its versions stay, and Nebi remembers this version so you can install it again.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    );
    await waitFor(() => expect(uninstall).toHaveFocus());
  });

  it('names a version made on this machine “You”, as the project page does', async () => {
    const { user } = renderApp('/projects', [
      listing([forecasting]),
      http.get(api('/projects/id-forecasting/versions/:version'), () =>
        HttpResponse.json({
          ...version('7', 'Added scipy for the new solver', ['latest']),
          author: 'sam.garcia',
          origin: 'created',
        }),
      ),
    ]);
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Uninstall this version?',
    });
    expect(await within(dialog).findByText(/^You · /)).toBeInTheDocument();
    expect(dialog).not.toHaveTextContent('sam.garcia');
  });

  it('Uninstall starts the job and closes the dialog', async () => {
    let calls = 0;
    const { user } = renderApp('/projects', [
      listing([forecasting]),
      versionDetail,
      http.post(api('/projects/id-forecasting/uninstall'), () => {
        calls += 1;
        return HttpResponse.json(
          { job: runningJob('job-u', 'uninstall', 'id-forecasting') },
          { status: 202 },
        );
      }),
      jobs,
    ]);
    await user.click(await screen.findByRole('button', { name: 'Uninstall' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByRole('button', { name: 'Uninstall' }));
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Uninstall this version?' }),
      ).not.toBeInTheDocument(),
    );
    expect(calls).toBe(1);
  });

  it.each([
    ['project_busy', 409],
    ['not_installed', 409],
    ['project_retired', 409],
    ['not_found', 404],
    ['forbidden_origin', 403],
    ['runner_closed', 503],
  ])(
    'says in the dialog why an uninstall was refused: %s',
    async (code, status) => {
      const { user } = renderApp('/projects', [
        listing([forecasting]),
        versionDetail,
        http.post(api('/projects/id-forecasting/uninstall'), () =>
          refusal(status, code, 'raw message'),
        ),
      ]);
      await user.click(
        await screen.findByRole('button', { name: 'Uninstall' }),
      );
      const dialog = await screen.findByRole('dialog');
      await user.click(
        within(dialog).getByRole('button', { name: 'Uninstall' }),
      );
      const { ERROR_TEXT } = await import('@/lib/errors');
      expect(
        await within(dialog).findByText(ERROR_TEXT[code] as string),
      ).toBeInTheDocument();
      expect(
        within(dialog).getByText('Couldn’t uninstall'),
      ).toBeInTheDocument();
    },
  );
});

describe('the projects list: delete', () => {
  async function openDelete(
    user: ReturnType<typeof renderApp>['user'],
    name: string,
  ) {
    const more = await screen.findByRole('button', {
      name: `More actions for ${name}`,
    });
    await user.click(more);
    await user.click(
      await screen.findByRole('menuitem', { name: 'Delete project…' }),
    );
    return {
      more,
      dialog: await screen.findByRole('dialog', {
        name: 'Delete this project?',
      }),
    };
  }

  it('the row menu opens the project or deletes it', async () => {
    const { user } = renderApp('/projects', [listing(all)]);
    await user.click(
      await screen.findByRole('button', { name: 'More actions for sandbox' }),
    );
    expect(
      await screen.findByRole('menuitem', { name: 'Open project' }),
    ).toHaveAttribute('href', '/projects/id-sandbox');
    expect(
      screen.getByRole('menuitem', { name: 'Delete project…' }),
    ).toBeInTheDocument();
  });

  it('deletes the records and keeps the files by default; Cancel returns focus', async () => {
    let query = 'unset';
    let projects = [forecasting, sandbox];
    const { user } = renderApp('/projects', [
      http.get(api('/projects'), () => HttpResponse.json({ projects })),
      http.delete(api('/projects/id-forecasting'), ({ request }) => {
        query = new URL(request.url).search;
        projects = [sandbox];
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    const first = await openDelete(user, 'forecasting');
    // The project page's wording: the one Delete project dialog.
    expect(first.dialog).toHaveTextContent(
      'The project and all its versions are removed from Nebi on this machine. Nothing is removed from the server or a registry.',
    );
    expect(first.dialog).toHaveTextContent(
      '/home/me/nebi-projects/forecasting',
    );
    await user.click(
      within(first.dialog).getByRole('button', { name: 'Cancel' }),
    );
    await waitFor(() => expect(first.more).toHaveFocus());

    const { dialog } = await openDelete(user, 'forecasting');
    expect(
      within(dialog).getByRole('checkbox', {
        name: 'Also delete the project folder',
      }),
    ).not.toBeChecked();
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole('link', { name: 'forecasting' }),
      ).not.toBeInTheDocument(),
    );
    expect(query).toBe('');
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText('forecasting deleted'),
    ).toBeInTheDocument();
  });

  it('keeps a long name and path inside the dialog', async () => {
    const long = {
      ...sandbox,
      name: `sandbox-${'x'.repeat(120)}`,
      path: `/home/me/${'deep/'.repeat(40)}sandbox`,
    };
    const { user } = renderApp('/projects', [listing([long])]);
    const { dialog } = await openDelete(user, long.name);
    // The grid's one column may shrink below its content (jsdom has no
    // layout; the end-to-end spec measures it).
    expect(dialog).toHaveClass('grid-cols-[minmax(0,1fr)]');
    expect(within(dialog).getByText(long.name)).toHaveClass('truncate');
    const path = within(dialog).getByText(long.path);
    expect(path).toHaveClass('break-all');
    expect(path.tagName).toBe('CODE');
  });

  it('with the folder option, deletes the folder in a watched job', async () => {
    let query = 'unset';
    const { user } = renderApp('/projects', [
      listing([sandbox]),
      http.delete(api('/projects/id-sandbox'), ({ request }) => {
        query = new URL(request.url).search;
        return HttpResponse.json(
          { job: runningJob('job-d', 'delete_files', 'id-sandbox') },
          { status: 202 },
        );
      }),
      jobs,
    ]);
    const { dialog } = await openDelete(user, 'sandbox');
    expect(dialog).not.toHaveTextContent('The project on the server stays.');
    await user.click(
      within(dialog).getByRole('checkbox', {
        name: 'Also delete the project folder',
      }),
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    await waitFor(() => expect(query).toBe('?delete_files=true'));
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText('Deleting sandbox…'),
    ).toBeInTheDocument();
  });

  it.each([
    ['protected_path', 'Nebi won’t use that folder.'],
    ['path_taken', 'That folder holds another project, or is inside one.'],
  ])('shows %s and offers to keep the folder', async (code, text) => {
    const urls: string[] = [];
    const { user } = renderApp('/projects', [
      listing([sandbox]),
      http.delete(api('/projects/id-sandbox'), ({ request }) => {
        urls.push(request.url);
        return request.url.includes('delete_files')
          ? refusal(409, code)
          : new HttpResponse(null, { status: 204 });
      }),
    ]);
    const { dialog } = await openDelete(user, 'sandbox');
    const option = within(dialog).getByRole('checkbox', {
      name: 'Also delete the project folder',
    });
    await user.click(option);
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t delete the project');
    expect(alert).toHaveTextContent(text);
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Delete and keep the folder',
      }),
    );
    await waitFor(() => expect(urls[1]).not.toContain('delete_files'));
  });

  it('says a busy project has a job, and links to it', async () => {
    const { user } = renderApp('/projects', [
      listing([sandbox]),
      http.delete(api('/projects/id-sandbox'), () =>
        refusal(409, 'project_busy', 'busy', {
          project_id: 'id-sandbox',
          job_ids: ['job-7'],
        }),
      ),
    ]);
    const { dialog } = await openDelete(user, 'sandbox');
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    expect(
      await within(dialog).findByText(
        'This project has a job running. Wait for it, or cancel it.',
      ),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByRole('link', { name: 'View job' }),
    ).toHaveAttribute('href', '/jobs/job-7');
  });

  it.each([
    ['not_found', 404],
    ['invalid_parameter', 422],
    ['forbidden_origin', 403],
  ])(
    'says in the dialog why a delete was refused: %s',
    async (code, status) => {
      const { user } = renderApp('/projects', [
        listing([sandbox]),
        http.delete(api('/projects/id-sandbox'), () =>
          refusal(status, code, ''),
        ),
      ]);
      const { dialog } = await openDelete(user, 'sandbox');
      await user.click(
        within(dialog).getByRole('button', { name: 'Delete project' }),
      );
      expect(
        await within(dialog).findByText('Couldn’t delete the project'),
      ).toBeInTheDocument();
      const { ERROR_TEXT } = await import('@/lib/errors');
      expect(
        within(dialog).getByText(ERROR_TEXT[code] as string),
      ).toBeInTheDocument();
    },
  );
});
