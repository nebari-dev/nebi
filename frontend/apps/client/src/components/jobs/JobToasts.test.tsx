import {
  act,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { projectsApi } from '@/api/projects';
import type { Job } from '@/api/types';
import { useStartJob } from '@/hooks/useStartJob';
import { importCancelled } from '@/lib/jobs';
import { type JobMessages, useWatchedJobs } from '@/store/watchedJobs';
import { server } from '@/test/msw';
import { api, refusal, renderApp, withQueryClient } from '@/test/render';
import { endAction, endToast } from './endToast';

const running = (id: string, project_name: string): Job => ({
  id,
  type: 'install',
  status: 'running',
  stage: 'install',
  project_id: 'p-1',
  project_name,
});

const slow = { timeout: 4000 };

function region() {
  return screen.getByRole('region', { name: 'Notifications' });
}

describe('useStartJob', () => {
  it('watches the job a call answers with', async () => {
    server.use(
      http.post(api('/projects/p-1/install'), () =>
        HttpResponse.json({ job: running('job-0', 'alpha') }, { status: 202 }),
      ),
    );
    const { result } = renderHook(
      () => useStartJob(() => projectsApi.install('p-1')),
      { wrapper: withQueryClient() },
    );
    await act(() => result.current.mutateAsync());
    expect(Object.keys(useWatchedJobs.getState().jobs)).toEqual(['job-0']);
  });
});

describe('the toast of a watched job', () => {
  it('shows the running job with Cancel, which cancels it; then says it was cancelled, with no action (x59)', async () => {
    let job = running('job-1', 'ml-baseline');
    let cancels = 0;
    const { user } = renderApp('/projects', [
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job)),
      http.post(api('/jobs/job-1/cancel'), () => {
        cancels += 1;
        job = { ...job, status: 'cancelled' };
        return HttpResponse.json(job);
      }),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() => useWatchedJobs.getState().watch(job));

    const toast = await within(region()).findByText('Installing ml-baseline…');
    const item = toast.closest('[data-slot="toast"]') as HTMLElement;
    expect(item).toHaveAttribute('data-variant', 'loading');
    // The title alone: the backend's stage name is not the user's text.
    expect(item).not.toHaveTextContent('install');
    await user.click(
      within(item).getByRole('button', { name: 'Cancel', hidden: true }),
    );
    expect(cancels).toBe(1);

    expect(
      await within(region()).findByText('Job cancelled', {}, slow),
    ).toBeVisible();
    expect(
      within(region()).getByText('Install on ml-baseline. Nothing changed.'),
    ).toBeInTheDocument();
    expect(useWatchedJobs.getState().jobs).toEqual({});
    const ended = within(region())
      .getByText('Job cancelled')
      .closest('[data-slot="toast"]') as HTMLElement;
    expect(
      within(ended).queryByRole('button', { name: 'Cancel', hidden: true }),
    ).toBeNull();
    expect(
      within(ended).queryByRole('button', { name: 'View job', hidden: true }),
    ).toBeNull();
  });

  it('reports a failure with the error map’s text, and invalidates the job type’s keys when it ends', async () => {
    let job = running('job-2', 'forecasting');
    let projectReads = 0;
    renderApp('/projects', [
      http.get(api('/projects'), () => {
        projectReads += 1;
        return HttpResponse.json({ projects: [] });
      }),
      http.get(api('/jobs/job-2'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { name: 'No projects yet' }, slow);
    const before = projectReads;
    act(() => useWatchedJobs.getState().watch(job));
    await within(region()).findByText('Installing forecasting…');

    job = {
      ...job,
      status: 'failed',
      error_code: 'project_busy',
      error: 'busy',
    };
    expect(
      await within(region()).findByText('Install failed', {}, slow),
    ).toBeVisible();
    expect(
      within(region()).getByText(
        'This project has a job running. Wait for it, or cancel it.',
      ),
    ).toBeInTheDocument();
    await waitFor(() => expect(projectReads).toBeGreaterThan(before));
  });

  it('reports success with Open project for a job that changed a project (c28)', async () => {
    let job = running('job-3', 'sandbox');
    const { user, router } = renderApp('/projects', [
      http.get(api('/jobs/job-3'), () => HttpResponse.json(job)),
      http.get(api('/projects/p-1'), () => refusal(404, 'not_found')),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() => useWatchedJobs.getState().watch(job));
    await within(region()).findByText('Installing sandbox…');
    job = { ...job, status: 'completed' };
    const done = await within(region()).findByText(
      'Install finished',
      {},
      slow,
    );
    const item = done.closest('[data-slot="toast"]') as HTMLElement;
    expect(item).toHaveAttribute('data-variant', 'success');
    expect(
      within(item).queryByRole('button', { name: 'View job', hidden: true }),
    ).toBeNull();
    await user.click(
      within(item).getByRole('button', { name: 'Open project', hidden: true }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-1'),
    );
  });
});

describe('the end of a watched job', () => {
  async function endWith(
    path: string,
    start: Job,
    end: Partial<Job>,
    messages?: JobMessages,
  ) {
    let job = start;
    const view = renderApp(path, [
      http.get(api(`/jobs/${start.id}`), () => HttpResponse.json(job)),
      http.get(api('/projects/p-1'), () => refusal(404, 'not_found')),
      http.get(api('/projects/p-1/versions'), () => refusal(404, 'not_found')),
      http.get(api('/jobs'), () => HttpResponse.json({ jobs: [] })),
    ]);
    act(() => useWatchedJobs.getState().watch(start, messages));
    await waitFor(() =>
      expect(within(region()).getAllByText(/…$/).length).toBeGreaterThan(0),
    );
    job = { ...start, ...end };
    await waitFor(() => expect(useWatchedJobs.getState().jobs).toEqual({}), {
      timeout: 4000,
    });
    const item = await waitFor(() => {
      const found = region().querySelector('[data-slot="toast"]');
      expect(found).not.toHaveAttribute('data-variant', 'loading');
      return found as HTMLElement;
    }, slow);
    return { ...view, item };
  }

  it('shows no raw message for a failure without an error_code, and links to the job', async () => {
    const { user, router, item } = await endWith(
      '/projects',
      running('job-4', 'forecasting'),
      { status: 'failed', error: 'exec: "pixi": executable file not found' },
    );
    expect(item).toHaveAttribute('data-variant', 'error');
    expect(within(item).getByText('Install failed')).toBeInTheDocument();
    expect(item).not.toHaveTextContent('pixi');
    expect(item).not.toHaveTextContent('Something went wrong');
    await user.click(
      within(item).getByRole('button', { name: 'View job', hidden: true }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/jobs/job-4'),
    );
  });

  it('shows no raw message for an error_code the error map does not know', async () => {
    const { item } = await endWith(
      '/projects',
      running('job-5', 'forecasting'),
      { status: 'failed', error_code: 'brand_new_code', error: 'raw words' },
    );
    expect(within(item).getByText('Install failed')).toBeInTheDocument();
    expect(item).not.toHaveTextContent('raw words');
  });

  it('keeps the title a screen gave for a failure', async () => {
    const { item } = await endWith(
      '/projects',
      running('job-6', 'forecasting'),
      { status: 'failed', error_code: 'project_busy' },
      { failed: 'Version couldn’t install' },
    );
    expect(
      within(item).getByText('Version couldn’t install'),
    ).toBeInTheDocument();
    expect(
      within(item).getByText(
        'This project has a job running. Wait for it, or cancel it.',
      ),
    ).toBeInTheDocument();
    expect(
      within(item).getByRole('button', { name: 'View job', hidden: true }),
    ).toBeInTheDocument();
  });

  it('offers View job, not Open project, for a publish', async () => {
    const { item } = await endWith(
      '/projects',
      { ...running('job-7', 'forecasting'), type: 'publish' },
      { status: 'completed' },
    );
    expect(
      within(item).getByRole('button', { name: 'View job', hidden: true }),
    ).toBeInTheDocument();
    expect(
      within(item).queryByRole('button', {
        name: 'Open project',
        hidden: true,
      }),
    ).toBeNull();
  });

  it('offers Open project on another page, and View job on the project’s own page', async () => {
    const { item } = await endWith('/jobs', running('job-8', 'forecasting'), {
      status: 'completed',
    });
    expect(
      within(item).getByRole('button', { name: 'Open project', hidden: true }),
    ).toBeInTheDocument();
    expect(
      endAction({ ...running('j', 'x'), status: 'completed' }, '/projects/p-1'),
    ).toEqual({ label: 'View job', to: '/jobs/j' });
    expect(
      endAction(
        { ...running('j', 'x'), status: 'completed' },
        '/projects/p-1/versions/v-1',
      ),
    ).toEqual({ label: 'View job', to: '/jobs/j' });
    expect(
      endAction(
        { ...running('j', 'x'), status: 'completed' },
        '/projects/p-10',
      ),
    ).toEqual({ label: 'Open project', to: '/projects/p-1' });
    expect(
      endAction(
        { ...running('j', 'x'), type: 'delete_files', status: 'completed' },
        '/projects',
      ),
    ).toEqual({ label: 'View job', to: '/jobs/j' });
    expect(
      endAction({ ...running('j', 'x'), status: 'cancelled' }, '/projects'),
    ).toBeUndefined();
  });
});

describe('what a screen adds to a watched job’s toast', () => {
  it('puts the screen’s action in place of Open project, and tells the screen it completed', async () => {
    let pushed = 0;
    let completedAt = '';
    let job = running('job-a', 'sandbox');
    const { user } = renderApp('/projects', [
      http.get(api('/jobs/job-a'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() =>
      useWatchedJobs.getState().watch(job, {
        completed: () => ({
          title: 'Version created',
          action: { label: 'Push to server', onClick: () => (pushed += 1) },
        }),
        onCompleted: (_job, { pathname }) => {
          completedAt = pathname;
        },
      }),
    );
    await within(region()).findByText('Installing sandbox…');
    job = { ...job, status: 'completed' };
    const done = await within(region()).findByText('Version created', {}, slow);
    const item = done.closest('[data-slot="toast"]') as HTMLElement;
    expect(
      within(item).queryByRole('button', {
        name: 'Open project',
        hidden: true,
      }),
    ).toBeNull();
    await user.click(
      within(item).getByRole('button', {
        name: 'Push to server',
        hidden: true,
      }),
    );
    expect(pushed).toBe(1);
    expect(completedAt).toBe('/projects');
  });

  it('has no action when the screen says so', async () => {
    let job = running('job-b', 'sandbox');
    renderApp('/projects', [
      http.get(api('/jobs/job-b'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() =>
      useWatchedJobs.getState().watch(job, {
        completed: () => ({ title: 'Version created', action: null }),
      }),
    );
    await within(region()).findByText('Installing sandbox…');
    job = { ...job, status: 'completed' };
    const done = await within(region()).findByText('Version created', {}, slow);
    const item = done.closest('[data-slot="toast"]') as HTMLElement;
    for (const name of ['Open project', 'View job', 'Cancel']) {
      expect(
        within(item).queryByRole('button', { name, hidden: true }),
      ).toBeNull();
    }
  });

  it('raises a failure again after the running toast was dismissed', async () => {
    let job = running('job-x', 'forecasting');
    const { user } = renderApp('/projects', [
      http.get(api('/jobs/job-x'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() => useWatchedJobs.getState().watch(job));
    const toast = await within(region()).findByText('Installing forecasting…');
    const item = toast.closest('[data-slot="toast"]') as HTMLElement;
    // The close control is out of the accessibility tree until the stack
    // is hovered or focused (packages/ui toast.tsx).
    await user.click(
      item.querySelector('[data-slot="toast-close"]') as HTMLElement,
    );
    await waitFor(() =>
      expect(
        within(region()).queryByText('Installing forecasting…'),
      ).toBeNull(),
    );

    job = { ...job, status: 'failed', error_code: 'project_busy' };
    expect(
      await within(region()).findByText('Install failed', {}, slow),
    ).toBeVisible();
    await waitFor(() => expect(useWatchedJobs.getState().jobs).toEqual({}));
  });

  it('says nothing more when a dismissed job completes', async () => {
    let job = running('job-y', 'forecasting');
    const { user } = renderApp('/projects', [
      http.get(api('/jobs/job-y'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() => useWatchedJobs.getState().watch(job));
    const toast = await within(region()).findByText('Installing forecasting…');
    const item = toast.closest('[data-slot="toast"]') as HTMLElement;
    // The close control is out of the accessibility tree until the stack
    // is hovered or focused (packages/ui toast.tsx).
    await user.click(
      item.querySelector('[data-slot="toast-close"]') as HTMLElement,
    );
    job = { ...job, status: 'completed' };
    await waitFor(() => expect(useWatchedJobs.getState().jobs).toEqual({}), {
      timeout: 4000,
    });
    expect(within(region()).queryByText(/forecasting/)).toBeNull();
  });

  it('hands the toast off while the job runs; only a failure raises another', async () => {
    let job: Job = {
      ...running('job-c', 'sandbox'),
      type: 'create',
      stage: 'lock',
    };
    renderApp('/projects', [
      http.get(api('/jobs/job-c'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() =>
      useWatchedJobs.getState().watch(job, {
        running: 'Creating sandbox…',
        handOff: (j) =>
          j.stage === 'install'
            ? {
                title: 'sandbox created',
                description: 'Its first version is saved. Installing it now.',
              }
            : null,
        failed: 'Couldn’t install sandbox',
      }),
    );
    await within(region()).findByText('Creating sandbox…');
    job = { ...job, stage: 'install' };
    const handed = await within(region()).findByText(
      'sandbox created',
      {},
      slow,
    );
    expect(handed.closest('[data-slot="toast"]')).toHaveAttribute(
      'data-variant',
      'success',
    );
    expect(useWatchedJobs.getState().jobs).not.toEqual({});
    job = { ...job, status: 'failed', error_code: 'lock_stale' };
    expect(
      await within(region()).findByText('Couldn’t install sandbox', {}, slow),
    ).toBeInTheDocument();
    await waitFor(() => expect(useWatchedJobs.getState().jobs).toEqual({}));
  });

  it('raises nothing more when a handed-off job completes', async () => {
    let job: Job = {
      ...running('job-d', 'sandbox'),
      type: 'create',
      stage: 'install',
    };
    renderApp('/projects', [
      http.get(api('/jobs/job-d'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() =>
      useWatchedJobs.getState().watch(job, {
        handOff: () => ({ title: 'sandbox created' }),
        completed: () => ({ title: 'Should not show' }),
      }),
    );
    await within(region()).findByText('sandbox created', {}, slow);
    job = { ...job, status: 'completed' };
    await waitFor(() => expect(useWatchedJobs.getState().jobs).toEqual({}), {
      timeout: 4000,
    });
    expect(within(region()).queryByText('Should not show')).toBeNull();
  });
});

describe('the cancelled toast of an import', () => {
  const importJob = (version_id?: string): Job => ({
    id: 'job-i',
    type: 'server_import',
    status: 'cancelled',
    stage: 'install',
    project_id: 'p-9',
    project_name: 'ml-baseline',
    install: true,
    ...(version_id ? { version_id } : {}),
  });

  it('says nothing changed when the cancel came before the import committed', () => {
    const messages = { cancelled: importCancelled('ml-baseline') };
    expect(endToast(importJob(), messages)).toMatchObject({
      title: 'Job cancelled',
      description: 'Import from server on ml-baseline. Nothing changed.',
    });
  });

  it('says the project was imported but not installed once it committed, with Open project', async () => {
    let job: Job = { ...importJob('v-1'), status: 'running' };
    const { user, router } = renderApp('/projects', [
      http.get(api('/jobs/job-i'), () => HttpResponse.json(job)),
      http.get(api('/projects/p-9'), () => refusal(404, 'not_found')),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' }, slow);
    act(() =>
      useWatchedJobs.getState().watch(job, {
        running: 'Importing ml-baseline…',
        cancelled: importCancelled('ml-baseline'),
      }),
    );
    await within(region()).findByText('Importing ml-baseline…');
    job = { ...job, status: 'cancelled' };

    const title = await within(region()).findByText(
      'Installation cancelled',
      {},
      slow,
    );
    const item = title.closest('[data-slot="toast"]') as HTMLElement;
    expect(item).toHaveTextContent(
      'ml-baseline was imported, but its environment wasn’t installed.',
    );
    await user.click(
      within(item).getByRole('button', { name: 'Open project', hidden: true }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-9'),
    );
  });
});
