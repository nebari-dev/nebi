import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Job } from '@/api/types';
import { useWatchedJobs } from '@/store/watchedJobs';
import { api, refusal, renderApp } from '@/test/render';
import { useProjectPageState } from './store';
import {
  project,
  projectHandlers,
  resetPageState,
  v1,
  v2,
  v3,
} from './testing';

beforeEach(resetPageState);

const toolbar = () => screen.getByRole('toolbar', { name: 'Version actions' });

function job(type: string, status = 'running', extra: object = {}) {
  return {
    id: 'job-1',
    type,
    status,
    project_id: 'p-1',
    project_name: 'Project_1',
    ...extra,
  };
}

/** Opens the page of v2, which is not installed. */
async function openV2(handlers: Parameters<typeof renderApp>[1] = []) {
  const view = renderApp(`/projects/p-1/versions/${v2.id}`, [
    ...handlers,
    ...projectHandlers(),
  ]);
  await screen.findByRole(
    'region',
    { name: '“Bumped Python to 3.12” (e1b2049)' },
    { timeout: 5000 },
  );
  return view;
}

describe('install', () => {
  it('installs the version, with the tooltip of what it replaces', async () => {
    let body: unknown;
    const { user } = await openV2([
      http.post(api('/projects/p-1/install'), async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({ job: job('install') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job('install'))),
    ]);
    const install = within(toolbar()).getByRole('button', { name: 'Install' });
    await user.hover(install);
    expect(
      await screen.findByText(/Installing this version replaces/),
    ).toHaveTextContent(
      'Installing this version replaces “Added scipy for the new solver” (7f3d2b1). Only one version is installed at a time.',
    );
    await user.click(install);
    await waitFor(() => expect(body).toEqual({ version_id: v2.id }));
  });

  it('asks before installing over changes in the folder, then forces it', async () => {
    const bodies: unknown[] = [];
    const { user } = await openV2([
      http.post(api('/projects/p-1/install'), async ({ request }) => {
        const b = (await request.json()) as { force?: boolean };
        bodies.push(b);
        if (!b.force) {
          return refusal(409, 'working_copy_modified', 'modified', {
            files: ['pixi.toml'],
          });
        }
        return HttpResponse.json({ job: job('install') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job('install'))),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Install' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Install over your changes?',
    });
    expect(dialog).toHaveTextContent(
      'The project folder has changes that aren’t in a version.',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Install anyway' }),
    );
    await waitFor(() =>
      expect(bodies).toEqual([
        { version_id: v2.id },
        { version_id: v2.id, force: true },
      ]),
    );
  });

  it.each([
    [
      'project_busy',
      'This project has a job running. Wait for it, or cancel it.',
    ],
    ['no_versions', 'This project has no version to install.'],
    ['working_copy_missing', 'The project folder is missing.'],
    ['project_retired', 'This project is being deleted.'],
    [
      'version_server_only',
      'That version is only on the server. Get it first.',
    ],
  ])('shows the refusal %s under the toolbar', async (code, text) => {
    const { user } = await openV2([
      http.post(api('/projects/p-1/install'), () =>
        refusal(
          409,
          code,
          code,
          code === 'project_busy' ? { job_ids: ['job-9'] } : {},
        ),
      ),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Install' }),
    );
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t install this version');
    expect(alert).toHaveTextContent(text);
    if (code === 'project_busy') {
      expect(
        within(alert).getByRole('link', { name: 'View job' }),
      ).toHaveAttribute('href', '/jobs/job-9');
    }
  });

  it.each(['not_found', 'runner_closed'])(
    'shows the refusal %s in the error map’s words',
    async (code) => {
      const { user } = await openV2([
        http.post(api('/projects/p-1/install'), () =>
          refusal(409, code, 'raw'),
        ),
      ]);
      await user.click(
        within(toolbar()).getByRole('button', { name: 'Install' }),
      );
      const alert = await screen.findByRole('alert');
      expect(alert).toHaveTextContent('Couldn’t install this version');
      expect(alert).not.toHaveTextContent(/^raw$/);
    },
  );

  it('disables Install with the reason while the project has a job', async () => {
    renderApp(
      `/projects/p-1/versions/${v2.id}`,
      projectHandlers({
        project: { state: 'uninstalling', job_id: 'job-2' },
      }),
    );
    await screen.findByRole(
      'region',
      { name: /Bumped Python/ },
      { timeout: 5000 },
    );
    expect(
      within(toolbar()).getByRole('button', { name: 'Install' }),
    ).toBeDisabled();
  });

  it('shows the install strip, then the done strip, of an install from this page', async () => {
    let status = 'running';
    let state = 'installed';
    const { user } = await openV2([
      http.get(api('/projects/p-1'), () =>
        HttpResponse.json({
          ...project,
          state,
          job_id: 'job-1',
          installed_version_id: status === 'completed' ? v2.id : v3.id,
        }),
      ),
      http.get(api('/projects/p-1/versions'), () =>
        HttpResponse.json({
          versions: [
            { ...v3, installed: status !== 'completed' },
            { ...v2, installed: status === 'completed' },
            v1,
          ],
        }),
      ),
      http.post(api('/projects/p-1/install'), () => {
        state = 'installing';
        return HttpResponse.json({ job: job('install') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(job('install', status, { stage: 'install' })),
      ),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Install' }),
    );
    expect(
      await screen.findByText(
        'Installing · installing packages',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View log' })).toHaveAttribute(
      'href',
      '/jobs/job-1',
    );
    status = 'completed';
    state = 'installed';
    expect(
      await screen.findByText(
        'Installed · ready to use on this machine',
        {},
        { timeout: 8000 },
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(
      screen.queryByText('Installed · ready to use on this machine'),
    ).not.toBeInTheDocument();
  }, 20000);

  it('shows how many packages are in place and the one put in place last (c14)', async () => {
    renderApp(`/projects/p-1/versions/${v2.id}`, [
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          job('install', 'running', {
            stage: 'install',
            version_id: v2.id,
            progress: {
              done: 12,
              total: 26,
              package: {
                name: 'numpy',
                version: '2.1.3',
                kind: 'conda',
                channel: 'https://conda.anaconda.org/conda-forge/',
                size: 7_900_000,
              },
            },
          }),
        ),
      ),
      ...projectHandlers({
        project: { state: 'installing', job_id: 'job-1' },
      }),
    ]);
    const strip = (
      await screen.findByText(
        'Installing · installing packages (12 of 26)',
        {},
        { timeout: 5000 },
      )
    ).closest('[role="status"]') as HTMLElement;
    expect(strip).toHaveTextContent(/numpy 2\.1\.3 · conda-forge · 7\.9\sMB/);
  });

  it('shows an install this page did not start, on the version its job names', async () => {
    renderApp(`/projects/p-1/versions/${v2.id}`, [
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(
          job('install', 'running', { stage: 'install', version_id: v2.id }),
        ),
      ),
      ...projectHandlers({
        project: { state: 'installing', job_id: 'job-1' },
      }),
    ]);
    expect(
      await screen.findByText(
        'Installing · installing packages',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'View log' })).toHaveAttribute(
      'href',
      '/jobs/job-1',
    );
    expect(
      within(toolbar()).getByRole('button', { name: /Installing/ }),
    ).toBeInTheDocument();
  });

  it('shows the failed install with View job', async () => {
    renderApp(`/projects/p-1/versions/${v2.id}`, [
      http.get(api('/jobs/job-3'), () =>
        HttpResponse.json(
          job('install', 'failed', {
            id: 'job-3',
            error_code: 'solve_failed',
            error: 'pixi failed',
          }),
        ),
      ),
      ...projectHandlers({
        project: {
          state: 'install_failed',
          job_id: 'job-3',
          installed_version_id: undefined,
        },
        versions: [{ ...v3, installed: false }, v2, v1],
      }),
    ]);
    const alert = await screen.findByRole('alert', {}, { timeout: 5000 });
    expect(alert).toHaveTextContent('The last install failed');
    expect(
      within(alert).getByRole('link', { name: 'View job' }),
    ).toHaveAttribute('href', '/jobs/job-3');
    expect(
      screen.getByRole('link', { name: 'Install failed' }),
    ).toHaveAttribute('href', '/jobs/job-3');
  });
});

describe('the install of a project created with install (x10)', () => {
  it('shows the install strip on its version, then the done strip', async () => {
    let status = 'running';
    useProjectPageState
      .getState()
      .setInstall('p-1', { versionId: '', jobId: 'job-1' });
    renderApp('/projects/p-1', [
      http.get(api('/projects/p-1'), () =>
        HttpResponse.json({
          ...project,
          state: status === 'completed' ? 'installed' : 'installing',
          job_id: 'job-1',
          installed_version_id: status === 'completed' ? v3.id : undefined,
        }),
      ),
      http.get(api('/projects/p-1/versions'), () =>
        HttpResponse.json({
          versions: [{ ...v3, installed: status === 'completed' }],
        }),
      ),
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(job('create', status, { stage: 'install' })),
      ),
      ...projectHandlers(),
    ]);
    // The create page watches the create job, as useCreateProjectJob does.
    act(() =>
      useWatchedJobs
        .getState()
        .watch(job('create', 'running', { stage: 'install' }) as Job),
    );
    expect(
      await screen.findByText(
        'Installing · installing packages',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    status = 'completed';
    expect(
      await screen.findByText(
        'Installed · ready to use on this machine',
        {},
        { timeout: 8000 },
      ),
    ).toBeInTheDocument();
  }, 20000);
});

describe('a failed install (x16)', () => {
  const failedProject = {
    state: 'install_failed',
    job_id: 'job-3',
    installed_version_id: undefined,
  } as const;
  const versions = [{ ...v3, installed: false }, v2, v1];

  it('names the version the install job was for, with the prototype’s words, never pixi’s', async () => {
    let installs = 0;
    const { user } = renderApp(`/projects/p-1/versions/${v2.id}`, [
      http.get(api('/jobs/job-3'), () =>
        HttpResponse.json(
          job('install', 'failed', {
            id: 'job-3',
            version_id: v2.id,
            error: 'pixi: HTTP status server error (500) downloading numpy',
            error_code: 'install_failed',
          }),
        ),
      ),
      http.post(api('/projects/p-1/install'), () => {
        installs += 1;
        return HttpResponse.json({ job: job('install') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job('install'))),
      ...projectHandlers({ project: failedProject, versions }),
    ]);
    const alert = await screen.findByRole('alert', {}, { timeout: 5000 });
    await waitFor(() =>
      expect(alert).toHaveTextContent('This version couldn’t install'),
    );
    expect(alert).toHaveTextContent(
      'A package download failed while installing.',
    );
    expect(alert).not.toHaveTextContent('pixi');
    expect(
      within(alert).getByRole('link', { name: 'View job' }),
    ).toHaveAttribute('href', '/jobs/job-3');
    // Try again in the banner, in place of the toolbar's Install.
    expect(
      within(toolbar()).queryByRole('button', { name: 'Install' }),
    ).toBeNull();
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(installs).toBe(1));
  });

  it('shows nothing on another version', async () => {
    renderApp(`/projects/p-1/versions/${v1.id}`, [
      http.get(api('/jobs/job-3'), () =>
        HttpResponse.json(
          job('install', 'failed', { id: 'job-3', version_id: v2.id }),
        ),
      ),
      ...projectHandlers({ project: failedProject, versions }),
    ]);
    await screen.findByRole(
      'region',
      { name: /Initial project creation/ },
      { timeout: 5000 },
    );
    // The failed job's version is known once its job is read.
    await waitFor(() =>
      expect(
        within(toolbar()).getByRole('button', { name: 'Install' }),
      ).toBeInTheDocument(),
    );
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });

  it('reads the project’s last install job when the project names no job, and says a typed failure in the error map’s words', async () => {
    let asked = '';
    renderApp(`/projects/p-1/versions/${v2.id}`, [
      http.get(api('/jobs'), ({ request }) => {
        asked = new URL(request.url).search;
        return HttpResponse.json({
          jobs: [
            job('install', 'failed', {
              id: 'job-7',
              version_id: v2.id,
              error_code: 'lock_stale',
              error: 'raw',
            }),
          ],
        });
      }),
      ...projectHandlers({
        project: { ...failedProject, job_id: undefined },
        versions,
      }),
    ]);
    const alert = await screen.findByRole('alert', {}, { timeout: 5000 });
    await waitFor(() =>
      expect(alert).toHaveTextContent('This version couldn’t install'),
    );
    expect(asked).toContain('type=install');
    expect(asked).toContain('limit=1');
    const { ERROR_TEXT } = await import('@/lib/errors');
    expect(alert).toHaveTextContent(ERROR_TEXT.lock_stale as string);
    expect(
      within(alert).getByRole('link', { name: 'View job' }),
    ).toHaveAttribute('href', '/jobs/job-7');
  });
});

describe('uninstall', () => {
  it('asks, then uninstalls', async () => {
    let called = false;
    const { user } = renderApp('/projects/p-1', [
      http.post(api('/projects/p-1/uninstall'), () => {
        called = true;
        return HttpResponse.json({ job: job('uninstall') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job('uninstall'))),
      ...projectHandlers(),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    const button = within(toolbar()).getByRole('button', {
      name: 'Uninstall · 1.2\u00a0GB',
    });
    await user.click(button);
    const dialog = await screen.findByRole('dialog', {
      name: 'Uninstall this version?',
    });
    expect(dialog).toHaveTextContent('Frees 1.2 GB on this machine.');
    expect(dialog).toHaveTextContent('Added scipy for the new solver');
    expect(dialog).toHaveTextContent(
      'Nebi remembers this version so you can install it again.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Uninstall' }));
    await waitFor(() => expect(called).toBe(true));
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Uninstall this version?' }),
      ).not.toBeInTheDocument(),
    );
    await waitFor(() => expect(button).toHaveFocus());
  });

  it.each([
    [
      'project_busy',
      'This project has a job running. Wait for it, or cancel it.',
    ],
    ['not_installed', 'This project isn’t installed.'],
    ['project_retired', 'This project is being deleted.'],
  ])('shows the refusal %s in the dialog', async (code, text) => {
    const { user } = renderApp('/projects/p-1', [
      http.post(api('/projects/p-1/uninstall'), () => refusal(409, code)),
      ...projectHandlers(),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(
      within(toolbar()).getByRole('button', {
        name: 'Uninstall · 1.2\u00a0GB',
      }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Uninstall this version?',
    });
    await user.click(within(dialog).getByRole('button', { name: 'Uninstall' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(text);
  });
});

describe('delete version', () => {
  it.each([
    [
      'a version on the server',
      { ...v3, sync_state: 'on_server' as const },
      'Versions on the server can’t be deleted.',
    ],
    ['an older version', v2, 'Delete the newer versions first.'],
  ])('is disabled with its reason on %s', async (_, version, reason) => {
    const { user } = renderApp(
      `/projects/p-1/versions/${version.id}`,
      projectHandlers({
        versions: [
          version.id === v3.id ? version : v3,
          version.id === v2.id ? version : v2,
          v1,
        ],
      }),
    );
    await screen.findByRole(
      'region',
      { name: new RegExp(version.description ?? '') },
      { timeout: 5000 },
    );
    const button = within(toolbar()).getByRole('button', {
      name: /Delete version/,
    });
    expect(button).toBeDisabled();
    await user.hover(button.parentElement as HTMLElement);
    expect(await screen.findByText(reason)).toBeInTheDocument();
  });

  it('is disabled on the only version', async () => {
    renderApp(
      '/projects/p-1',
      projectHandlers({ versions: [{ ...v3, installed: false }] }),
    );
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    expect(
      within(toolbar()).getByRole('button', { name: 'Delete version' }),
    ).toBeDisabled();
  });

  it('deletes the newest version that is not installed, and selects the next one', async () => {
    let url = '';
    const { user, router } = renderApp('/projects/p-1', [
      http.delete(api('/projects/p-1/versions/:version'), ({ request }) => {
        url = request.url;
        return new HttpResponse(null, { status: 204 });
      }),
      // Once deleted, the list no longer holds it.
      http.get(api('/projects/p-1/versions'), () =>
        HttpResponse.json({
          versions: url
            ? [{ ...v2, installed: true }, v1]
            : [{ ...v3, installed: false }, { ...v2, installed: true }, v1],
        }),
      ),
      ...projectHandlers({
        versions: [{ ...v3, installed: false }, { ...v2, installed: true }, v1],
      }),
    ]);
    await screen.findByRole(
      'region',
      { name: /Bumped Python/ },
      { timeout: 5000 },
    );
    await user.click(screen.getByRole('link', { name: /Added scipy/ }));
    await screen.findByRole('region', { name: /Added scipy/ });
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Delete version' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Delete this version?',
    });
    expect(dialog).toHaveTextContent(
      'It’s only on this machine and can’t be recovered.',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete version' }),
    );
    await waitFor(() =>
      expect(url).toContain(`/projects/p-1/versions/${v3.id}`),
    );
    expect(url).not.toContain('forget_publications');
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-1'),
    );
    expect(
      (await screen.findAllByText('Version deleted'))[0],
    ).toBeInTheDocument();
  });

  it('offers to forget the publications of a published version', async () => {
    const urls: string[] = [];
    const { user } = renderApp('/projects/p-1', [
      http.delete(api('/projects/p-1/versions/:version'), ({ request }) => {
        urls.push(request.url);
        if (!request.url.includes('forget_publications')) {
          return refusal(409, 'version_published', 'published', {
            publications: [],
          });
        }
        return new HttpResponse(null, { status: 204 });
      }),
      ...projectHandlers({ versions: [{ ...v3, installed: false }, v2, v1] }),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Delete version' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Delete this version?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete version' }),
    );
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'That version is published. Unpublish or forget it first.',
    );
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Delete and forget publications',
      }),
    );
    await waitFor(() => expect(urls[1]).toContain('forget_publications=true'));
  });

  it.each([
    'version_not_head',
    'version_installed',
    'only_version',
    'version_on_server',
    'version_server_only',
    'ambiguous_version',
    'project_busy',
    'invalid_request',
    'invalid_parameter',
    'not_found',
  ])('shows the refusal %s in the dialog', async (code) => {
    const { user } = renderApp('/projects/p-1', [
      http.delete(api('/projects/p-1/versions/:version'), () =>
        refusal(409, code, `raw ${code}`),
      ),
      ...projectHandlers({ versions: [{ ...v3, installed: false }, v2, v1] }),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Delete version' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Delete this version?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete version' }),
    );
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t delete the version');
  });

  it('uninstalls the installed version first, then deletes it', async () => {
    let deleted = false;
    let status = 'idle';
    const { user, router } = renderApp(`/projects/p-1/versions/${v3.id}`, [
      // The project is busy while it uninstalls: the dialog stays and waits.
      http.get(api('/projects/p-1'), () =>
        HttpResponse.json({
          ...project,
          ...(status === 'running'
            ? { state: 'uninstalling', job_id: 'job-1' }
            : {}),
          ...(status === 'completed'
            ? { state: 'not_installed', installed_version_id: undefined }
            : {}),
        }),
      ),
      http.post(api('/projects/p-1/uninstall'), () => {
        status = 'running';
        return HttpResponse.json({ job: job('uninstall') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(job('uninstall', status)),
      ),
      http.delete(api('/projects/p-1/versions/:version'), () => {
        deleted = true;
        return new HttpResponse(null, { status: 204 });
      }),
      http.get(api('/projects/p-1/versions'), () =>
        HttpResponse.json({
          versions: deleted
            ? [v2, v1]
            : [{ ...v3, installed: status !== 'completed' }, v2, v1],
        }),
      ),
      ...projectHandlers(),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(
      within(toolbar()).getByRole('button', {
        name: 'Uninstall and delete version',
      }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Uninstall and delete this version?',
    });
    expect(dialog).toHaveTextContent('It’s uninstalled first, then deleted.');
    await user.click(
      within(dialog).getByRole('button', { name: 'Uninstall and delete' }),
    );
    expect(
      await within(dialog).findByRole('button', { name: /Uninstalling/ }),
    ).toBeDisabled();
    expect(deleted).toBe(false);
    status = 'completed';
    await waitFor(() => expect(deleted).toBe(true), { timeout: 8000 });
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-1'),
    );
  }, 20000);
});

describe('delete project', () => {
  it('deletes the records and keeps the folder', async () => {
    let url = '';
    const { user, router } = renderApp('/projects/p-1', [
      http.delete(api('/projects/p-1'), ({ request }) => {
        url = request.url;
        return new HttpResponse(null, { status: 204 });
      }),
      ...projectHandlers(),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(screen.getByRole('button', { name: 'Delete project' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Delete this project?',
    });
    expect(dialog).toHaveTextContent(
      'Nothing is removed from the server or a registry.',
    );
    // The one dialog of the page and the list names the project in a card.
    expect(within(dialog).getByText('Project_1')).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects'),
    );
    expect(url).not.toContain('delete_files');
    expect(
      (await screen.findAllByText('Project_1 deleted'))[0],
    ).toBeInTheDocument();
  });

  it('deletes the folder too, in a job', async () => {
    let url = '';
    const { user, router } = renderApp('/projects/p-1', [
      http.delete(api('/projects/p-1'), ({ request }) => {
        url = request.url;
        return HttpResponse.json({ job: job('delete_files') }, { status: 202 });
      }),
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json(job('delete_files')),
      ),
      ...projectHandlers(),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(screen.getByRole('button', { name: 'Delete project' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Delete this project?',
    });
    await user.click(
      within(dialog).getByRole('checkbox', {
        name: /Also delete the project folder/,
      }),
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    await waitFor(() => expect(url).toContain('delete_files=true'));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects'),
    );
  });

  it.each([
    ['protected_path', 'Nebi won’t use that folder.'],
    ['path_taken', 'That folder holds another project, or is inside one.'],
  ])(
    'offers to keep the folder when it is refused with %s',
    async (code, text) => {
      const urls: string[] = [];
      const { user } = renderApp('/projects/p-1', [
        http.delete(api('/projects/p-1'), ({ request }) => {
          urls.push(request.url);
          return request.url.includes('delete_files')
            ? refusal(409, code)
            : new HttpResponse(null, { status: 204 });
        }),
        ...projectHandlers(),
      ]);
      await screen.findByRole(
        'region',
        { name: /Added scipy/ },
        { timeout: 5000 },
      );
      await user.click(screen.getByRole('button', { name: 'Delete project' }));
      const dialog = await screen.findByRole('dialog', {
        name: 'Delete this project?',
      });
      await user.click(
        within(dialog).getByRole('checkbox', { name: /Also delete/ }),
      );
      await user.click(
        within(dialog).getByRole('button', { name: 'Delete project' }),
      );
      expect(await within(dialog).findByRole('alert')).toHaveTextContent(text);
      await user.click(
        within(dialog).getByRole('button', {
          name: 'Delete and keep the folder',
        }),
      );
      await waitFor(() => expect(urls[1]).not.toContain('delete_files'));
    },
  );

  it.each([
    [
      'project_busy',
      'This project has a job running. Wait for it, or cancel it.',
    ],
    ['not_found', ''],
  ])('shows the refusal %s', async (code, text) => {
    const { user } = renderApp('/projects/p-1', [
      http.delete(api('/projects/p-1'), () =>
        refusal(
          409,
          code,
          code,
          code === 'project_busy' ? { job_ids: ['job-9'] } : {},
        ),
      ),
      ...projectHandlers(),
    ]);
    await screen.findByRole(
      'region',
      { name: /Added scipy/ },
      { timeout: 5000 },
    );
    await user.click(screen.getByRole('button', { name: 'Delete project' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Delete this project?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Delete project' }),
    );
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t delete the project');
    if (text) expect(alert).toHaveTextContent(text);
  });
});

describe('server-only version', () => {
  it('shows only Compare in the toolbar, and no Edit tags', async () => {
    renderApp(`/projects/p-1/versions/${v2.id}`, [
      http.get(api('/projects/p-1/sync'), () =>
        HttpResponse.json({ link: { id: 'l-1' }, state: 'behind', tags: [] }),
      ),
      ...projectHandlers({
        project: { server_links: [{ id: 'l-1', active: true, status: 'ok' }] },
        versions: [
          { ...v2, sync_state: 'server_only', installed: false },
          { ...v3, sync_state: 'on_server' },
          { ...v1, sync_state: 'on_server' },
        ],
      }),
    ]);
    const details = await screen.findByRole(
      'region',
      { name: /Bumped Python/ },
      { timeout: 5000 },
    );
    const buttons = within(toolbar()).getAllByRole('button');
    expect(buttons.map((b) => b.textContent)).toEqual(['Compare']);
    expect(
      within(details).queryByRole('button', { name: 'Edit tags' }),
    ).not.toBeInTheDocument();
    expect(details).toHaveTextContent('Not downloaded');
    // Its files are read from this machine's copy of the server's line.
    expect(
      await within(details).findByRole('button', { name: 'Files' }),
    ).toBeInTheDocument();
    expect(
      await within(details).findByRole('tab', { name: /^Specified/ }),
    ).toBeInTheDocument();
  });
});
