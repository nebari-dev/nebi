import {
  act,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { Job } from '@/api/types';
import { useInstall } from '@/hooks/useProjects';
import { useWatchedJobs } from '@/store/watchedJobs';
import { server } from '@/test/msw';
import { api, renderApp, withQueryClient } from '@/test/render';

const running = (id: string, project_name: string): Job => ({
  id,
  type: 'install',
  status: 'running',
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
    const { result } = renderHook(() => useInstall('p-1'), {
      wrapper: withQueryClient(),
    });
    await act(() => result.current.mutateAsync({}));
    expect(Object.keys(useWatchedJobs.getState().jobs)).toEqual(['job-0']);
  });
});

describe('the toast of a watched job', () => {
  it('shows the running job with Cancel, which cancels it; then says it was cancelled and links to the job', async () => {
    let job = running('job-1', 'ml-baseline');
    let cancels = 0;
    const { user, router } = renderApp('/projects', [
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job)),
      http.post(api('/jobs/job-1/cancel'), () => {
        cancels += 1;
        job = { ...job, status: 'cancelled' };
        return HttpResponse.json(job);
      }),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' });
    act(() => useWatchedJobs.getState().watch(job));

    const toast = await within(region()).findByText('Installing ml-baseline…');
    const item = toast.closest('[data-slot="toast"]') as HTMLElement;
    expect(item).toHaveAttribute('data-variant', 'loading');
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
    await user.click(
      within(region()).getByRole('button', { name: 'View job', hidden: true }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/jobs/job-1'),
    );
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
    await screen.findByRole('heading', { name: 'No projects yet' });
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

  it('reports success', async () => {
    let job = running('job-3', 'sandbox');
    renderApp('/projects', [
      http.get(api('/jobs/job-3'), () => HttpResponse.json(job)),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Projects' });
    act(() => useWatchedJobs.getState().watch(job));
    await within(region()).findByText('Installing sandbox…');
    job = { ...job, status: 'completed' };
    const done = await within(region()).findByText(
      'Install finished',
      {},
      slow,
    );
    expect(done.closest('[data-slot="toast"]')).toHaveAttribute(
      'data-variant',
      'success',
    );
  });
});
