import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { api, connection, refusal, renderApp } from '@/test/render';

// The job page follows its log stream (740 part 5); jsdom has no
// EventSource, so these tests get one that never sends anything.
vi.stubGlobal(
  'EventSource',
  class {
    static CLOSED = 2;
    readyState = 0;
    onerror = null;
    addEventListener() {}
    close() {}
  },
);

const job = {
  id: 'job-1',
  type: 'install',
  status: 'running',
  project_id: 'p-1',
  project_name: 'ml-baseline',
};

describe('the frame', () => {
  it('has the brand, the four areas, Help and Theme, and no server pill when not connected', async () => {
    renderApp('/projects');
    const banner = await screen.findByRole('banner');
    expect(
      within(banner).getByRole('link', { name: 'Nebi home' }),
    ).toBeInTheDocument();
    const nav = within(banner).getByRole('navigation');
    expect(
      within(nav)
        .getAllByRole('link')
        .map((link) => link.textContent),
    ).toEqual(['Projects', 'Server', 'Registries', 'Jobs']);
    expect(within(nav).getByRole('link', { name: 'Projects' })).toHaveAttribute(
      'aria-current',
      'page',
    );
    expect(
      within(banner).getByRole('button', { name: 'Help' }),
    ).toBeInTheDocument();
    expect(
      within(banner).getByRole('button', { name: 'Theme' }),
    ).toBeInTheDocument();
    await screen.findByRole('heading', { name: 'No projects yet' });
    expect(
      within(banner).queryByRole('link', { name: /^Connected to/ }),
    ).not.toBeInTheDocument();
  });

  it('shows the server pill while connected, linking to the Server page', async () => {
    const { user, router } = renderApp('/projects', [
      http.get(api('/server'), () =>
        HttpResponse.json({ connection, linked_projects: 0 }),
      ),
    ]);
    const pill = await screen.findByRole('link', {
      name: 'Connected to nebi.example.org. Open the Server page',
    });
    expect(pill).toHaveTextContent('nebi.example.org');
    await user.click(pill);
    await waitFor(() => expect(router.state.location.pathname).toBe('/server'));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Server' }),
    ).toBeInTheDocument();
  });

  it('has no tour yet in Help, and the Docs link', async () => {
    const { user } = renderApp('/projects');
    await user.click(await screen.findByRole('button', { name: 'Help' }));
    expect(
      await screen.findByRole('menuitem', {
        name: 'No tour for this page yet',
      }),
    ).toHaveAttribute('aria-disabled', 'true');
    expect(
      screen.getByRole('menuitem', { name: /^Docs\s?\(opens in a new tab\)$/ }),
    ).toHaveAttribute('href', 'https://github.com/nebari-dev/nebi');
  });

  it('underlines the area of a page below its list, which stays a link', async () => {
    renderApp('/jobs/job-1', [
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job)),
    ]);
    const jobs = await screen.findByRole('link', { name: 'Jobs' });
    expect(jobs).not.toHaveAttribute('aria-current');
    expect(jobs.className).toContain('after:bg-primary');
  });
});

describe('the routes', () => {
  const placeholders: [string, string][] = [
    ['/projects', 'Projects'],
    ['/projects/new', 'New project'],
    ['/projects/p-1/compare', 'Compare versions'],
    ['/jobs', 'Jobs'],
    ['/registries', 'Registries'],
    ['/server', 'Server'],
  ];

  it.each(placeholders)(
    '%s shows its page inside the frame',
    async (path, title) => {
      renderApp(path);
      expect(
        await screen.findByRole('heading', { level: 1, name: title }),
      ).toBeInTheDocument();
      expect(screen.getByRole('banner')).toBeInTheDocument();
    },
  );

  it('/ goes to /projects', async () => {
    const { router } = renderApp('/');
    await screen.findByRole('heading', { level: 1, name: 'Projects' });
    expect(router.state.location.pathname).toBe('/projects');
  });

  it('/projects/:id shows the project, after the shared loading state', async () => {
    renderApp('/projects/p-1', [
      http.get(api('/projects/p-1'), () =>
        HttpResponse.json({ id: 'p-1', name: 'ml-baseline' }),
      ),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'ml-baseline' }),
    ).toBeInTheDocument();
  });

  // The version pages of part 4 of https://github.com/nebari-dev/nebi/issues/740.
  it.each([
    ['/projects/p-1/versions/4a2e9f1', 'ml-baseline'],
    ['/projects/p-1/versions/new', 'New version of ml-baseline'],
  ])('%s shows its page inside the frame', async (path, title) => {
    const version = { id: '4a2e9f1'.padEnd(64, '0'), description: 'First' };
    renderApp(path, [
      http.get(api('/projects/p-1'), () =>
        HttpResponse.json({
          id: 'p-1',
          name: 'ml-baseline',
          latest_version_id: version.id,
        }),
      ),
      http.get(api('/projects/p-1/versions'), () =>
        HttpResponse.json({ versions: [version] }),
      ),
      http.get(api(`/projects/p-1/versions/${version.id}/spec`), () =>
        HttpResponse.json({ platforms: ['linux-64'], dependencies: [] }),
      ),
      http.get(api(`/projects/p-1/versions/${version.id}/pixi.toml`), () =>
        HttpResponse.text('[workspace]\nplatforms = ["linux-64"]\n'),
      ),
      http.get(api(`/projects/p-1/versions/${version.id}/packages`), () =>
        HttpResponse.json({ packages: [] }),
      ),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: title }),
    ).toBeInTheDocument();
    expect(screen.getByRole('banner')).toBeInTheDocument();
  });

  it('/jobs/:id shows the job', async () => {
    renderApp('/jobs/job-1', [
      http.get(api('/jobs/job-1'), () => HttpResponse.json(job)),
    ]);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Install' }),
    ).toBeInTheDocument();
  });

  it('a page whose data fails shows what failed, why, and Try again', async () => {
    // An unknown job has the prototype's own "Job not found" page
    // (740 part 5), so the shared failed state shows on another refusal.
    renderApp('/jobs/gone', [
      http.get(api('/jobs/gone'), () =>
        refusal(500, 'internal_error', 'database is locked'),
      ),
    ]);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t load the job');
    expect(alert).toHaveTextContent('Something went wrong in Nebi. Try again.');
    expect(alert).not.toHaveTextContent('500');
    expect(alert).not.toHaveTextContent('database is locked');
    expect(
      within(alert).getByRole('button', { name: 'Try again' }),
    ).toBeInTheDocument();
  });

  it.each([
    '/login',
    '/auth/callback',
    '/settings',
    '/admin',
    '/admin/users',
    '/remote/projects/1',
    '/registries/1',
    '/no-such-page',
  ])('%s, removed or unknown, is not found', async (path) => {
    renderApp(path);
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Page not found' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('banner')).toBeInTheDocument();
  });
});

describe('the session', () => {
  it('is over when the API answers 401: the app shows the session-over page and nothing retries', async () => {
    let calls = 0;
    renderApp('/projects', [
      http.get(api('/projects'), () => {
        calls += 1;
        return refusal(401, 'unauthorized', 'missing or invalid session');
      }),
    ]);
    expect(
      await screen.findByRole('heading', { name: 'This session has ended' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/Open the address Nebi printed/)).toBeVisible();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(screen.queryByRole('banner')).not.toBeInTheDocument();
    const before = calls;
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(calls).toBe(before);
  });
});
