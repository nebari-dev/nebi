import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Job } from '@/api/types';
import { useListState } from '@/store/listState';
import { api, refusal, renderApp } from '@/test/render';
import {
  aJob,
  FakeEventSource,
  PROJECT,
  projectsHandler,
  VERSION,
  versionHandler,
} from './testing';

afterEach(() => {
  useListState.getState().reset();
  vi.unstubAllGlobals();
});

const projects = projectsHandler;

/** GET /jobs answering jobs, recording each request's query. */
function jobsHandler(
  answer: (query: URLSearchParams) => { jobs: Job[]; next_cursor?: string },
) {
  const queries: URLSearchParams[] = [];
  const handler = http.get(api('/jobs'), ({ request }) => {
    const query = new URL(request.url).searchParams;
    queries.push(query);
    const { jobs, next_cursor = '' } = answer(query);
    return HttpResponse.json({ jobs, next_cursor });
  });
  return { handler, queries };
}

function table() {
  return screen.getByRole('table');
}

function rows() {
  return within(table()).getAllByRole('row').slice(1);
}

describe('the Jobs list', () => {
  it('lists the jobs newest first, each with its version, project, status, start and duration', async () => {
    const { handler, queries } = jobsHandler(() => ({
      jobs: [
        aJob({
          id: 'job-2',
          type: 'create_version',
          version_id: VERSION,
        }),
        aJob({
          id: 'job-3',
          type: 'pull',
          status: 'pending',
          started_at: undefined,
          finished_at: undefined,
        }),
        aJob({ id: 'job-4', status: 'failed' }),
        aJob({
          id: 'job-5',
          type: 'reset_to_server',
          status: 'cancelled',
          project_name: undefined,
          project_id: 'gone-project',
        }),
      ],
    }));
    renderApp('/jobs', [handler, projects, versionHandler]);

    expect(
      await screen.findByRole('heading', { level: 1, name: 'Jobs' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Background tasks running on this machine'),
    ).toBeInTheDocument();
    await screen.findByRole('table');
    expect(queries[0].get('sort')).toBe('newest');
    expect(queries[0].get('limit')).toBe('50');
    expect(queries[0].has('cursor')).toBe(false);

    const headers = within(table())
      .getAllByRole('columnheader')
      .map((h) => h.textContent);
    expect(headers).toEqual([
      'Job',
      'Project',
      'Status',
      'Started',
      'Duration',
    ]);
    expect(
      within(table()).getByRole('columnheader', { name: 'Started' }),
    ).toHaveAttribute('aria-sort', 'descending');

    // The version the job recorded names it.
    expect(
      await screen.findByRole('link', {
        name: 'Create version “Added scipy for the new solver” (7f3d2b1)',
      }),
    ).toHaveAttribute('href', '/jobs/job-2');
    const [created, pull, failed, cancelled] = rows();
    expect(
      within(created).getByRole('link', { name: 'alpha' }),
    ).toHaveAttribute('href', `/projects/${PROJECT}`);
    expect(within(created).getByText('Succeeded')).toBeInTheDocument();
    expect(within(created).getByText('42s')).toBeInTheDocument();
    expect(within(pull).getByText('Queued')).toBeInTheDocument();
    // An empty cell is the em dash of the projects list and the prototype.
    expect(within(pull).getByText('\u2014')).toBeInTheDocument();
    expect(within(failed).getByText('Failed')).toBeInTheDocument();
    expect(
      within(cancelled).getByRole('link', {
        name: 'Use the server’s versions',
      }),
    ).toBeInTheDocument();
    expect(within(cancelled).getByText('Cancelled')).toBeInTheDocument();
    // A project that is gone is "Deleted project", never its ID, and not a link.
    expect(within(cancelled).getByText('Deleted project')).toBeInTheDocument();
    expect(within(cancelled).queryByText('gone-project')).toBeNull();
    expect(
      within(cancelled).queryByRole('link', { name: 'Deleted project' }),
    ).toBeNull();
  });

  // The jobs that act on a version name it, from the version_id the API
  // sets when they are submitted, as the prototype writes them (c60):
  // Push “Added scipy for the new solver” (7f3d2b1).
  it.each([
    ['install', 'Install'],
    ['uninstall', 'Uninstall'],
    ['publish', 'Publish'],
    ['unpublish', 'Unpublish'],
    ['push', 'Push'],
  ] as const)('names the version of a %s job', async (type, label) => {
    const { handler } = jobsHandler(() => ({
      jobs: [aJob({ id: 'job-v', type, version_id: VERSION })],
    }));
    renderApp('/jobs', [handler, projects, versionHandler]);
    expect(
      await screen.findByRole('link', {
        name: `${label} “Added scipy for the new solver” (7f3d2b1)`,
      }),
    ).toHaveAttribute('href', '/jobs/job-v');
  });

  it('names no version for a job without one, and none for a project that is gone', async () => {
    const { handler } = jobsHandler(() => ({
      jobs: [
        aJob({ id: 'job-a', type: 'pull' }),
        aJob({
          id: 'job-b',
          type: 'install',
          version_id: VERSION,
          project_name: undefined,
        }),
      ],
    }));
    renderApp('/jobs', [handler, projects]);
    await screen.findByRole('table');
    const [pull, gone] = rows();
    expect(
      within(pull).getByRole('link', { name: 'Pull' }),
    ).toBeInTheDocument();
    // MSW refuses any request not handled: no version is read for it.
    expect(
      within(gone).getByRole('link', { name: 'Install' }),
    ).toBeInTheDocument();
    expect(within(gone).getByText('Deleted project')).toBeInTheDocument();
  });

  it('keeps the name of a deleted project on its jobs, marked deleted, not a link', async () => {
    const { handler } = jobsHandler(() => ({
      jobs: [
        aJob({
          id: 'job-g',
          project_id: 'gone-project',
          project_name: 'old-name',
        }),
      ],
    }));
    renderApp('/jobs', [handler, projects]);
    await screen.findByRole('table');
    const [row] = rows();
    expect(
      await within(row).findByText('old-name (deleted)'),
    ).toBeInTheDocument();
    expect(within(row).queryByRole('link', { name: /old-name/ })).toBeNull();
  });

  it('reads no version of a deleted project, also before the projects are read', async () => {
    const { handler } = jobsHandler(() => ({
      jobs: [
        aJob({
          id: 'job-g',
          type: 'create',
          project_id: 'gone-project',
          project_name: 'old-name',
          version_id: VERSION,
        }),
      ],
    }));
    let release: () => void = () => {};
    const answered = new Promise<void>((resolve) => {
      release = resolve;
    });
    let versionReads = 0;
    renderApp('/jobs', [
      handler,
      http.get(api('/projects'), async () => {
        await answered;
        return HttpResponse.json({
          projects: [{ id: PROJECT, name: 'alpha' }],
        });
      }),
      http.get(api('/projects/gone-project/versions/:version'), () => {
        versionReads++;
        return refusal(404, 'not_found');
      }),
    ]);
    await screen.findByRole('table');
    release();
    const [row] = rows();
    expect(
      await within(row).findByText('old-name (deleted)'),
    ).toBeInTheDocument();
    expect(versionReads).toBe(0);
  });

  it('opens a job from its row', async () => {
    const { handler } = jobsHandler(() => ({ jobs: [aJob()] }));
    vi.stubGlobal('EventSource', FakeEventSource);
    const { user, router } = renderApp('/jobs', [
      handler,
      projects,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
    ]);
    const row = (await screen.findAllByRole('row'))[1];
    await user.click(within(row).getByText('Succeeded'));
    expect(router.state.location.pathname).toBe('/jobs/job-1');
  });

  it('says when no job has run yet', async () => {
    const { handler } = jobsHandler(() => ({ jobs: [] }));
    renderApp('/jobs', [handler, projects]);
    expect(
      await screen.findByText('No jobs have run on this machine yet.'),
    ).toBeInTheDocument();
  });

  it('shows why the list could not load, and tries again', async () => {
    let fail = true;
    const { handler } = jobsHandler(() => ({ jobs: [aJob()] }));
    const { user } = renderApp('/jobs', [
      http.get(api('/jobs'), () =>
        fail ? refusal(500, 'internal_error') : undefined,
      ),
      handler,
      projects,
    ]);
    expect(
      await screen.findByText('Couldn’t load the jobs'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Something went wrong in Nebi. Try again.'),
    ).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('table')).toBeInTheDocument();
    expect(screen.queryByText('Couldn’t load the jobs')).toBeNull();
  });

  it('shows the invalid_parameter refusal in words', async () => {
    renderApp('/jobs', [
      http.get(api('/jobs'), () =>
        refusal(422, 'invalid_parameter', 'unknown status "x"'),
      ),
      projects,
    ]);
    expect(
      await screen.findByText('Nebi doesn’t accept a value in that request.'),
    ).toBeInTheDocument();
  });

  it('filters by status, type and project on the server, and clears the filters', async () => {
    const { handler, queries } = jobsHandler((query) => ({
      jobs:
        query.get('status') || query.get('type') || query.get('project_id')
          ? []
          : [aJob()],
    }));
    const { user } = renderApp('/jobs', [handler, projects]);
    await screen.findByRole('link', { name: 'alpha' });

    await user.click(
      screen.getByRole('button', { name: 'Status: All. Change filter' }),
    );
    const statusMenu = await screen.findByRole('menu');
    expect(
      within(statusMenu)
        .getAllByRole('menuitemradio')
        .map((item) => item.textContent),
    ).toEqual(['All', 'Queued', 'Running', 'Succeeded', 'Failed', 'Cancelled']);
    await user.click(
      within(statusMenu).getByRole('menuitemradio', { name: 'Failed' }),
    );
    await waitFor(() => expect(queries.at(-1)?.get('status')).toBe('failed'));
    expect(
      await screen.findByRole('button', {
        name: 'Status: Failed. Change filter',
      }),
    ).toBeInTheDocument();
    expect(
      await screen.findByText('No jobs match these filters.'),
    ).toBeInTheDocument();

    await user.click(
      screen.getByRole('button', { name: 'Job type: All. Change filter' }),
    );
    const typeMenu = await screen.findByRole('menu');
    const types = within(typeMenu)
      .getAllByRole('menuitemradio')
      .map((item) => item.textContent);
    expect(types).toEqual([
      'All job types',
      'Create project',
      'Create version',
      'Delete files',
      'Import from registry',
      'Import from server',
      'Install',
      'Keep my versions',
      'Publish',
      'Pull',
      'Push',
      'Uninstall',
      'Unpublish',
      'Use the server’s versions',
    ]);
    await user.click(
      within(typeMenu).getByRole('menuitemradio', { name: 'Keep my versions' }),
    );
    await waitFor(() => expect(queries.at(-1)?.get('type')).toBe('rebase'));

    await user.click(
      screen.getByRole('combobox', { name: 'Project: All. Change filter' }),
    );
    // A combobox: the search box keeps focus, the choices are a listbox.
    const projectSearch = await screen.findByRole('combobox', {
      name: 'Search projects',
    });
    const choices = () =>
      within(screen.getByRole('listbox', { name: 'Projects' }))
        .queryAllByRole('option')
        .map((item) => item.textContent);
    await user.type(projectSearch, 'pro');
    expect(choices()).toEqual(['All', 'Project_1']);
    await user.clear(projectSearch);
    await user.type(projectSearch, 'zzz');
    expect(choices()).toEqual(['All']);
    expect(screen.getByText('No match')).toBeInTheDocument();
    await user.clear(projectSearch);
    await user.click(screen.getByRole('option', { name: 'alpha' }));
    await waitFor(() =>
      expect(queries.at(-1)?.get('project_id')).toBe(PROJECT),
    );

    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await screen.findByRole('link', { name: 'alpha' });
    const last = queries.at(-1) as URLSearchParams;
    expect(
      last.has('status') || last.has('type') || last.has('project_id'),
    ).toBe(false);
    expect(
      screen.getByRole('button', { name: 'Status: All. Change filter' }),
    ).toBeInTheDocument();
  });

  it('searches the loaded jobs by type and project', async () => {
    const { handler } = jobsHandler(() => ({
      jobs: [
        aJob({ id: 'job-1', type: 'install' }),
        aJob({
          id: 'job-2',
          type: 'push',
          project_name: 'beta',
          project_id: 'p-2',
        }),
      ],
    }));
    const { user } = renderApp('/jobs', [handler, projects]);
    await screen.findByRole('link', { name: 'beta' });
    const search = screen.getByRole('searchbox', { name: 'Search jobs' });
    await user.type(search, 'push');
    expect(rows()).toHaveLength(1);
    expect(
      within(rows()[0]).getByRole('link', { name: 'beta' }),
    ).toBeInTheDocument();
    await user.clear(search);
    await user.type(search, 'ALPHA');
    expect(rows()).toHaveLength(1);
    expect(
      within(rows()[0]).getByRole('link', { name: 'Install' }),
    ).toBeInTheDocument();
    await user.clear(search);
    await user.type(search, 'zzz');
    expect(
      screen.getByText('No jobs match these filters.'),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    expect(search).toHaveValue('');
    expect(rows()).toHaveLength(2);
  });

  it('sorts oldest first from the Started column', async () => {
    const { handler, queries } = jobsHandler(() => ({ jobs: [aJob()] }));
    const { user } = renderApp('/jobs', [handler, projects]);
    await screen.findByRole('link', { name: 'alpha' });
    await user.click(screen.getByRole('button', { name: 'Started' }));
    await waitFor(() => expect(queries.at(-1)?.get('sort')).toBe('oldest'));
    expect(
      screen.getByRole('columnheader', { name: 'Started' }),
    ).toHaveAttribute('aria-sort', 'ascending');
  });

  it('loads the next page with the cursor', async () => {
    const { handler, queries } = jobsHandler((query) =>
      query.get('cursor') === 'c1'
        ? {
            jobs: [
              aJob({ id: 'job-2', project_name: 'beta', project_id: 'p-2' }),
            ],
          }
        : { jobs: [aJob({ id: 'job-1' })], next_cursor: 'c1' },
    );
    const { user } = renderApp('/jobs', [handler, projects]);
    await screen.findByRole('link', { name: 'alpha' });
    expect(screen.queryByRole('link', { name: 'beta' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(
      await screen.findByRole('link', { name: 'beta' }),
    ).toBeInTheDocument();
    expect(queries.at(-1)?.get('cursor')).toBe('c1');
    expect(rows()).toHaveLength(2);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('keeps the search, filters and sort while the window is open', async () => {
    const { handler } = jobsHandler(() => ({ jobs: [aJob()] }));
    vi.stubGlobal('EventSource', FakeEventSource);
    const { user, router } = renderApp('/jobs', [
      handler,
      projects,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
    ]);
    await screen.findByRole('link', { name: 'alpha' });
    await user.type(
      screen.getByRole('searchbox', { name: 'Search jobs' }),
      'inst',
    );
    await user.click(
      screen.getByRole('button', { name: 'Status: All. Change filter' }),
    );
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitemradio', {
        name: 'Succeeded',
      }),
    );
    await user.click(screen.getByRole('button', { name: 'Started' }));
    // Leave the list for real: the list's own heading would satisfy a wait
    // for "a heading" before the job's page has replaced it.
    await router.navigate('/jobs/job-1');
    await waitFor(() =>
      expect(
        screen.queryByRole('searchbox', { name: 'Search jobs' }),
      ).not.toBeInTheDocument(),
    );
    await router.navigate('/jobs');
    expect(
      await screen.findByRole('searchbox', { name: 'Search jobs' }),
    ).toHaveValue('inst');
    expect(
      screen.getByRole('button', { name: 'Status: Succeeded. Change filter' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('columnheader', { name: 'Started' }),
    ).toHaveAttribute('aria-sort', 'ascending');
  });

  it('keeps the rows on screen while a filter change loads', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { user } = renderApp('/jobs', [
      http.get(api('/jobs'), async ({ request }) => {
        if (new URL(request.url).searchParams.get('status')) await gate;
        return HttpResponse.json({ jobs: [aJob()], next_cursor: '' });
      }),
      projects,
    ]);
    await screen.findByRole('link', { name: 'alpha' });
    await user.click(
      screen.getByRole('button', { name: 'Status: All. Change filter' }),
    );
    await user.click(
      within(await screen.findByRole('menu')).getByRole('menuitemradio', {
        name: 'Succeeded',
      }),
    );
    expect(screen.getByRole('link', { name: 'alpha' })).toBeInTheDocument();
    expect(screen.queryByText('Loading the jobs')).toBeNull();
    release();
  });
});
