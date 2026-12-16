import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Job } from '@/api/types';
import { useWatchedJobs } from '@/store/watchedJobs';
import { api, refusal, renderApp } from '@/test/render';
import {
  aJob,
  FakeEventSource,
  PROJECT,
  projectsHandler,
  VERSION,
  versionHandler,
} from './testing';

beforeEach(() => {
  vi.stubGlobal('EventSource', FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
  FakeEventSource.last = undefined;
});

function region() {
  return screen.getByRole('region', { name: 'Notifications' });
}

async function stream() {
  await waitFor(() => expect(FakeEventSource.last).toBeDefined());
  return FakeEventSource.last as FakeEventSource;
}

const running = aJob({
  id: 'job-1',
  status: 'running',
  finished_at: undefined,
});

describe('a job’s page', () => {
  it('shows a running job, its live log, and Cancel job, which cancels it', async () => {
    let job: Job = running;
    let cancels = 0;
    const { user } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job)),
      http.post(api('/jobs/job-1/cancel'), () => {
        cancels += 1;
        job = {
          ...job,
          status: 'cancelled',
          finished_at: '2026-12-15T11:34:40Z',
        };
        return HttpResponse.json(job);
      }),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Install' }),
    ).toBeInTheDocument();
    const crumbs = screen.getByRole('navigation', { name: 'breadcrumb' });
    expect(within(crumbs).getByRole('link', { name: 'Jobs' })).toHaveAttribute(
      'href',
      '/jobs',
    );
    expect(screen.getByText('Running')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'alpha' })).toHaveAttribute(
      'href',
      `/projects/${PROJECT}`,
    );
    expect(screen.getByText('Ended').nextSibling).toHaveTextContent('\u2014');

    const source = await stream();
    expect(new URL(source.url).pathname).toBe('/api/v1/jobs/job-1/logs/stream');
    expect(screen.getByText('Streaming: job in progress')).toBeInTheDocument();
    act(() => source.log('Running: pixi install --frozen\n'));
    act(() => source.log('INFO installing environment default\n'));
    expect(screen.getByRole('log', { name: 'Job log' })).toHaveTextContent(
      'Running: pixi install --frozen INFO installing environment default',
    );

    await user.click(screen.getByRole('button', { name: 'Cancel job' }));
    expect(cancels).toBe(1);
    expect(await screen.findByText('Cancelled')).toBeInTheDocument();
    expect(
      await within(region()).findByText('Job cancelled'),
    ).toBeInTheDocument();
    expect(
      within(region()).getByText('Install on alpha. Nothing changed.'),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'View project' })).toBeEnabled();
    expect(screen.queryByText('Streaming: job in progress')).toBeNull();
  });

  it('leaves the toast of a watched job to the job’s own toast', async () => {
    let job: Job = running;
    const { user } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job)),
      http.post(api('/jobs/job-1/cancel'), () => {
        job = { ...job, status: 'cancelled' };
        return HttpResponse.json(job);
      }),
    ]);
    await screen.findByRole('heading', { level: 1, name: 'Install' });
    act(() => useWatchedJobs.getState().watch(running));
    await user.click(screen.getByRole('button', { name: 'Cancel job' }));
    await screen.findByText('Cancelled');
    await waitFor(() =>
      expect(within(region()).getAllByText('Job cancelled')).toHaveLength(1),
    );
  });

  it.each([
    ['not_cancellable', 409, 'Removing files can’t be stopped part way.'],
    ['unknown_job', 404, 'That job isn’t on this machine any more.'],
  ])('shows a cancel refused with %s', async (code, status, words) => {
    const { user } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(running)),
      http.post(api('/jobs/job-1/cancel'), () => refusal(status, code)),
    ]);
    await user.click(await screen.findByRole('button', { name: 'Cancel job' }));
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Couldn’t cancel the job');
    expect(banner).toHaveTextContent(words);
  });

  it('cannot cancel a file removal, and says why', async () => {
    const { user } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json({ ...running, type: 'delete_files' }),
      ),
    ]);
    const button = await screen.findByRole('button', { name: 'Cancel job' });
    expect(button).toBeDisabled();
    await user.hover(button.parentElement as HTMLElement);
    expect(
      await screen.findByText('Removing files can’t be stopped part way.'),
    ).toBeInTheDocument();
  });

  it('waits for a queued job to start', async () => {
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          aJob({
            type: 'pull',
            status: 'pending',
            started_at: undefined,
            finished_at: undefined,
          }),
        ),
      ),
    ]);
    expect(
      await screen.findByText(
        'Waiting to start. The log appears once the job runs.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Queued')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Cancel job' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Copy' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Download' })).toBeDisabled();
    expect(screen.getByText('Started').nextSibling).toHaveTextContent('\u2014');
    expect(screen.getByText('Duration').nextSibling).toHaveTextContent(
      '\u2014',
    );
  });

  it('names the version a job recorded', async () => {
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          aJob({ type: 'create_version', version_id: VERSION }),
        ),
      ),
      versionHandler,
    ]);
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Create version “Added scipy for the new solver” (7f3d2b1)',
      }),
    ).toBeInTheDocument();
    expect(screen.getByText('Succeeded')).toBeInTheDocument();
    expect(screen.getByText('Duration').nextSibling).toHaveTextContent('42s');
  });

  // c63: Install “Initial project creation” (c73e19a), in the breadcrumb
  // and the heading, for each job type that acts on a version.
  it.each([
    ['install', 'Install'],
    ['uninstall', 'Uninstall'],
    ['publish', 'Publish'],
    ['unpublish', 'Unpublish'],
    ['push', 'Push'],
  ] as const)(
    'names the version of a %s job in the breadcrumb and the heading',
    async (type, label) => {
      renderApp('/jobs/job-1', [
        projectsHandler,
        http.get(api('/jobs/job-1'), () =>
          HttpResponse.json(aJob({ type, version_id: VERSION })),
        ),
        versionHandler,
      ]);
      const title = `${label} “Added scipy for the new solver” (7f3d2b1)`;
      expect(
        await screen.findByRole('heading', { level: 1, name: title }),
      ).toBeInTheDocument();
      const crumbs = screen.getByRole('navigation', { name: 'breadcrumb' });
      expect(crumbs).toHaveTextContent(`Jobs${title}`);
    },
  );

  it('says why a job failed, with its error_details in words', async () => {
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          aJob({
            type: 'push',
            status: 'failed',
            error: 'push refused',
            error_code: 'not_latest',
            error_details: {
              host: 'nebi.example.org',
              latest_version_id: VERSION,
              missing: [
                {
                  id: VERSION,
                  description: 'Bumped Python to 3.12',
                  pushed_by: 'jordan.lee',
                },
              ],
              missing_count: 1,
            },
          }),
        ),
      ),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Job failed');
    expect(banner).toHaveTextContent(
      'There are new versions on the server. Get them first.',
    );
    expect(banner).toHaveTextContent(
      'nebi.example.org has 1 version this machine doesn’t have:',
    );
    expect(banner).toHaveTextContent(
      '“Bumped Python to 3.12” (7f3d2b1), pushed by jordan.lee',
    );
  });

  it('says to see the log for a failed job that has no code, and puts its error in the log (c63)', async () => {
    const failed = aJob({
      status: 'failed',
      error: 'pixi install failed: exit status 1',
    });
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(failed)),
    ]);
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Job failed');
    expect(banner).toHaveTextContent(
      'This job couldn’t be completed successfully. Please see logs for details.',
    );
    expect(banner).not.toHaveTextContent('pixi install failed');
    const source = await stream();
    act(() => {
      source.log('Error:   × failed to fetch python\n');
      source.emit('done', JSON.stringify(failed));
    });
    // The log keeps pixi's own lines, then the job's message as its last.
    await waitFor(() =>
      expect(screen.getByRole('log', { name: 'Job log' })).toHaveTextContent(
        'Error: × failed to fetch python [nebi] pixi install failed: exit status 1',
      ),
    );
  });

  it('adds nothing to the log of a failed job whose log already has its error', async () => {
    const failed = aJob({ status: 'failed', error: 'exit status 1' });
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(failed)),
    ]);
    const source = await stream();
    act(() => {
      source.log('pixi: exit status 1\n');
      source.emit('done', JSON.stringify(failed));
    });
    const log = screen.getByRole('log', { name: 'Job log' });
    await waitFor(() => expect(log).toHaveTextContent('pixi: exit status 1'));
    expect(log).not.toHaveTextContent('[nebi]');
  });

  it('says when the job is not on this machine any more', async () => {
    const { user, router } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => refusal(404, 'unknown_job')),
      http.get(api('/jobs'), () =>
        HttpResponse.json({ jobs: [], next_cursor: '' }),
      ),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Job not found' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('It may have been cleared from this machine.'),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('link', { name: 'Back to Jobs' }));
    expect(router.state.location.pathname).toBe('/jobs');
  });

  it('shows why the job could not load, and tries again', async () => {
    let fail = true;
    const { user } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        fail ? refusal(500, 'internal_error') : HttpResponse.json(aJob()),
      ),
    ]);
    expect(
      await screen.findByText('Couldn’t load the job'),
    ).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Try again' }));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Install' }),
    ).toBeInTheDocument();
  });

  it('names a project that is gone “Deleted project”, never its ID, and offers no way into it', async () => {
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          aJob({ project_name: undefined, project_id: 'gone-project' }),
        ),
      ),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Install' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Project').nextSibling).toHaveTextContent(
      'Deleted project',
    );
    expect(screen.queryByText('gone-project', { exact: false })).toBeNull();
    expect(screen.getByRole('button', { name: 'View project' })).toBeDisabled();
  });

  it('keeps the name of a deleted project, marked deleted, with no way into it', async () => {
    renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          aJob({ project_name: 'old-name', project_id: 'gone-project' }),
        ),
      ),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Install' }),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByText('Project').nextSibling).toHaveTextContent(
        'old-name (deleted)',
      ),
    );
    expect(screen.queryByRole('link', { name: /old-name/ })).toBeNull();
    expect(screen.getByRole('button', { name: 'View project' })).toBeDisabled();
  });

  it('opens the project from View project', async () => {
    const { user, router } = renderApp('/jobs/job-1', [
      projectsHandler,
      http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
      http.get(api(`/projects/${PROJECT}`), () => refusal(404, 'not_found')),
    ]);
    await user.click(
      await screen.findByRole('button', { name: 'View project' }),
    );
    expect(router.state.location.pathname).toBe(`/projects/${PROJECT}`);
  });

  describe('the log', () => {
    async function withLog(text: string) {
      const view = renderApp('/jobs/job-1', [
        projectsHandler,
        http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
      ]);
      const source = await stream();
      act(() => {
        source.log(text);
        source.emit('done', JSON.stringify(aJob()));
      });
      return view;
    }

    it('finds lines and marks each match', async () => {
      const { user } = await withLog(
        'Running: pixi install\nINFO downloading numpy\nINFO downloading scipy\nDone\n',
      );
      const search = screen.getByRole('searchbox', { name: 'Search logs' });
      await user.type(search, 'download');
      expect(screen.getByRole('status')).toHaveTextContent('2 matching lines');
      expect(
        screen.getByRole('log', { name: 'Job log' }).querySelectorAll('mark'),
      ).toHaveLength(2);
      await user.clear(search);
      await user.type(search, 'numpy');
      expect(screen.getByRole('status')).toHaveTextContent('1 matching line');
      await user.clear(search);
      await user.type(search, 'zzz');
      expect(screen.getByRole('status')).toHaveTextContent('No matching lines');
    });

    it('copies the log', async () => {
      const { user } = await withLog('line one\nline two\n');
      await user.click(screen.getByRole('button', { name: 'Copy' }));
      expect(await navigator.clipboard.readText()).toBe('line one\nline two\n');
      expect(
        await within(region()).findByText('Log copied'),
      ).toBeInTheDocument();
    });

    it('says when the log could not be copied', async () => {
      const { user } = await withLog('line one\n');
      vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(
        new Error('denied'),
      );
      await user.click(screen.getByRole('button', { name: 'Copy' }));
      expect(
        await within(region()).findByText('Couldn’t copy the log'),
      ).toBeInTheDocument();
      expect(
        within(region()).getByText(
          'Select the text in the log and copy it instead.',
        ),
      ).toBeInTheDocument();
    });

    it('downloads the log from a link in the browser', async () => {
      await withLog('line one\n');
      const link = await screen.findByRole('link', { name: 'Download' });
      expect(new URL(link.getAttribute('href') as string).pathname).toBe(
        '/api/v1/jobs/job-1/logs',
      );
      expect(link).toHaveAttribute('download');
    });

    it('notes the start of a log that was not kept', async () => {
      renderApp('/jobs/job-1', [
        projectsHandler,
        http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
      ]);
      const source = await stream();
      act(() => {
        source.emit('skipped', '2048');
        source.log('the rest\n');
      });
      expect(
        screen.getByText(
          'The first 2 kB of this log aren’t kept: Nebi keeps the last 1 MiB of a job’s output.',
        ),
      ).toBeInTheDocument();
    });
  });

  describe('in the desktop window', () => {
    const desktop = http.get(api('/capabilities'), () =>
      HttpResponse.json({ folder_picker: true, save_file: true }),
    );

    it('reads the log by polling, not by a stream', async () => {
      renderApp('/jobs/job-1', [
        projectsHandler,
        desktop,
        http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
        http.get(api('/jobs/job-1/logs'), () =>
          HttpResponse.text('Running: pixi install --frozen\n'),
        ),
      ]);
      expect(
        await screen.findByRole('log', { name: 'Job log' }),
      ).toHaveTextContent('Running: pixi install --frozen');
      expect(FakeEventSource.last).toBeUndefined();
    });

    function desktopWithLog(
      save: Parameters<typeof http.post>[1],
    ): ReturnType<typeof renderApp> {
      return renderApp('/jobs/job-1', [
        projectsHandler,
        desktop,
        http.get(api('/jobs/job-1'), () => HttpResponse.json(aJob())),
        http.get(api('/jobs/job-1/logs'), () => HttpResponse.text('line\n')),
        http.post(api('/desktop/save-file'), save),
      ]);
    }

    it('saves the log through the native save dialog', async () => {
      let body: unknown;
      const { user } = desktopWithLog(async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({
          path: '/home/me/alpha-install-job-1.log',
          size_bytes: 5,
        });
      });
      await screen.findByRole('log', { name: 'Job log' });
      await user.click(screen.getByRole('button', { name: 'Download' }));
      expect(
        await within(region()).findByText('Log saved'),
      ).toBeInTheDocument();
      expect(
        within(region()).getByText('/home/me/alpha-install-job-1.log'),
      ).toBeInTheDocument();
      expect(body).toEqual({ kind: 'job_log', job_id: 'job-1' });
    });

    it('does nothing when the dialog is cancelled', async () => {
      let saves = 0;
      const { user } = desktopWithLog(() => {
        saves += 1;
        return new HttpResponse(null, { status: 204 });
      });
      await screen.findByRole('log', { name: 'Job log' });
      await user.click(screen.getByRole('button', { name: 'Download' }));
      await waitFor(() => expect(saves).toBe(1));
      await waitFor(() =>
        expect(screen.getByRole('button', { name: 'Download' })).toBeEnabled(),
      );
      expect(within(region()).queryByText('Log saved')).toBeNull();
    });

    it.each([
      [
        'invalid_path',
        422,
        'The log can’t be written there. Choose another place.',
      ],
      ['unknown_job', 404, 'That job isn’t on this machine any more.'],
      [
        'window_not_ready',
        503,
        'The desktop window isn’t open yet. Try again in a moment.',
      ],
      [
        'save_file_unavailable',
        404,
        'Saving a file needs the desktop app. Use the download link.',
      ],
    ])('shows a save refused with %s', async (code, status, words) => {
      const { user } = desktopWithLog(() => refusal(status, code));
      await screen.findByRole('log', { name: 'Job log' });
      await user.click(screen.getByRole('button', { name: 'Download' }));
      expect(
        await within(region()).findByText('Couldn’t save the log'),
      ).toBeInTheDocument();
      expect(within(region()).getByText(words)).toBeInTheDocument();
    });
  });
});
