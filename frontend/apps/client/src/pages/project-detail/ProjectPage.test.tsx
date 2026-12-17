import { act, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { api, refusal, renderApp } from '@/test/render';
import { projectHandlers, resetPageState, v1, v2, v3 } from './testing';

beforeEach(resetPageState);

const toolbar = () => screen.getByRole('toolbar', { name: 'Version actions' });
const rail = () => screen.getByRole('navigation', { name: 'Version history' });

describe('the project page', () => {
  it('loads, then shows the header, the rail and the installed version', async () => {
    renderApp('/projects/p-1', projectHandlers());
    expect(
      await screen.findByRole('status', { name: /^Loading/ }),
    ).toBeInTheDocument();
    expect(
      // The first test of the file also waits for the page's code.
      await screen.findByRole(
        'heading',
        { level: 1, name: 'Project_1' },
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    const crumbs = screen.getByRole('navigation', { name: 'breadcrumb' });
    expect(
      within(crumbs).getByRole('link', { name: 'Projects' }),
    ).toHaveAttribute('href', '/projects');
    expect(screen.getByText('/home/user/Project_1')).toBeInTheDocument();
    const details = await screen.findByRole('region', {
      name: '“Added scipy for the new solver” (7f3d2b1)',
    });
    expect(
      within(details).getByRole('heading', {
        level: 2,
        name: 'Added scipy for the new solver',
      }),
    ).toBeInTheDocument();
    expect(details).toHaveTextContent('sam.garcia (you) ·');
    expect(within(details).getByText('Installed')).toBeInTheDocument();
    const actions = toolbar();
    for (const name of [
      'Uninstall · 1.2\u00a0GB',
      'Push to server',
      'Compare',
      'Publish',
      'Uninstall and delete version',
    ]) {
      expect(within(actions).getByRole('button', { name })).toBeInTheDocument();
    }
    expect(
      within(actions).getByRole('link', { name: 'Create new version' }),
    ).toHaveAttribute('href', `/projects/p-1/versions/new?from=${v3.id}`);
    // Pushing and comparing are other parts': disabled here.
    expect(
      within(actions).getByRole('button', { name: 'Push to server' }),
    ).toBeDisabled();
    expect(
      within(actions).getByRole('button', { name: 'Publish' }),
    ).toBeEnabled();
    // A version this machine made reads "You"; one from elsewhere its author.
    const rows = within(rail()).getAllByRole('link');
    expect(rows).toHaveLength(3);
    expect(rows[0]).toHaveAttribute('aria-current', 'page');
    expect(rows[0]).toHaveTextContent('You ·');
    expect(rows[1]).toHaveTextContent('alex.kim ·');
    // Three tags in a row show one and "+2".
    expect(within(rows[2]).getByText('prod')).toBeInTheDocument();
    expect(
      within(rows[2]).getByLabelText('2 more tags: gpu, old'),
    ).toBeInTheDocument();
  });

  it('shows no Pull, no Unlink and a disabled Share on a project with no server link', async () => {
    renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('heading', { level: 1, name: 'Project_1' });
    expect(
      screen.queryByRole('button', { name: 'Pull' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Unlink from server' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Share' })).toBeDisabled();
  });

  it('shows Pull (disabled with no server connection), Unlink and the sync markers on a linked project', async () => {
    renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/sync'), () =>
        HttpResponse.json({ link: { id: 'l-1' }, state: 'ahead', tags: [] }),
      ),
      ...projectHandlers({
        project: {
          server_links: [
            {
              id: 'l-1',
              active: true,
              status: 'ok',
              server_project_name: 'Project_1',
            },
          ],
        },
        versions: [
          { ...v3, sync_state: 'ready_to_push' },
          { ...v2, sync_state: 'on_server' },
          { ...v1, sync_state: 'on_server' },
        ],
      }),
    ]);
    await screen.findByRole('region', { name: /Added scipy/ });
    expect(screen.getByRole('button', { name: 'Pull' })).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Unlink from server' }),
    ).toBeEnabled();
    const rows = within(rail()).getAllByRole('link');
    expect(rows[0]).toHaveTextContent('Not pushed');
    expect(rows[1]).not.toHaveTextContent('Not pushed');
    const details = screen.getByRole('region', { name: /Added scipy/ });
    expect(within(details).getByText('Not pushed')).toBeInTheDocument();
  });

  it('selects a version from the rail by its link', async () => {
    const { user, router } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('region', { name: /Added scipy/ });
    await user.click(
      within(rail()).getByRole('link', { name: /Bumped Python/ }),
    );
    expect(router.state.location.pathname).toBe(
      `/projects/p-1/versions/${v2.id}`,
    );
    const details = await screen.findByRole('region', {
      name: '“Bumped Python to 3.12” (e1b2049)',
    });
    expect(
      within(details).getByRole('button', { name: 'Install' }),
    ).toBeEnabled();
  });

  it('keeps the rail, the focus and the view of the packages when another version is chosen', async () => {
    const { user } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('region', { name: /Added scipy/ });
    await user.click(await screen.findByRole('tab', { name: /All Resolved/ }));
    await user.click(await screen.findByRole('combobox', { name: 'Platform' }));
    await user.click(
      await screen.findByRole('option', { name: 'linux-aarch64' }),
    );
    const before = rail();
    const link = within(before).getByRole('link', { name: /Bumped Python/ });
    await user.click(link);
    await screen.findByRole('region', { name: /Bumped Python/ });
    expect(rail()).toBe(before);
    expect(link).toHaveFocus();
    expect(
      await screen.findByRole('tab', { name: /All Resolved/ }),
    ).toHaveAttribute('aria-selected', 'true');
    expect(
      await screen.findByRole('combobox', { name: 'Platform' }),
    ).toHaveTextContent('linux-aarch64');
  });

  it('keeps the packages on screen while another platform is read', async () => {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const { user } = renderApp('/projects/p-1', [
      http.get(
        api('/projects/p-1/versions/:version/packages'),
        async ({ request }) => {
          if (request.url.includes('linux-aarch64')) await held;
          return undefined;
        },
      ),
      ...projectHandlers(),
    ]);
    await user.click(await screen.findByRole('tab', { name: /All Resolved/ }));
    const cell = await screen.findByRole('cell', { name: '3.12.7' });
    await user.click(screen.getByRole('combobox', { name: 'Platform' }));
    await user.click(
      await screen.findByRole('option', { name: 'linux-aarch64' }),
    );
    expect(cell).toBeInTheDocument();
    expect(cell.closest('[aria-busy]')).not.toBeNull();
    release();
    await waitFor(() =>
      expect(document.querySelector('[aria-busy="true"]')).toBeNull(),
    );
  });

  it('shows the name the projects list had while the project loads', async () => {
    const { router } = renderApp('/projects', [
      http.get(api('/projects'), () =>
        HttpResponse.json({ projects: [{ id: 'p-1', name: 'Project_1' }] }),
      ),
      http.get(api('/projects/p-1'), () => new Promise<never>(() => {})),
      ...projectHandlers(),
    ]);
    await screen.findByRole('link', { name: 'Project_1' });
    await act(() => router.navigate('/projects/p-1'));
    expect(
      await screen.findByRole('status', { name: 'Loading the project' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { level: 1, name: 'Project_1' }),
    ).toBeInTheDocument();
  });

  it('opens a version from its URL by a prefix or a tag', async () => {
    renderApp('/projects/p-1/versions/stable', projectHandlers());
    expect(
      await screen.findByRole('region', {
        name: '“Bumped Python to 3.12” (e1b2049)',
      }),
    ).toBeInTheDocument();
  });

  it('says so when the URL names no version of the project', async () => {
    renderApp('/projects/p-1/versions/nothing', projectHandlers());
    expect(
      await screen.findByRole('heading', { name: 'Version not found' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Show the project’s versions' }),
    ).toHaveAttribute('href', '/projects/p-1');
  });

  it('shows a project that is gone as not found', async () => {
    renderApp('/projects/p-1', [
      http.get(api('/projects/p-1'), () => refusal(404, 'not_found')),
    ]);
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Project not found',
      }),
    ).toBeInTheDocument();
  });

  it('shows a failed load with Try again, which loads it', async () => {
    let fail = true;
    const { user } = renderApp('/projects/p-1', [
      http.get(api('/projects/p-1'), () =>
        fail ? refusal(500, 'internal_error', 'boom') : undefined,
      ),
      ...projectHandlers(),
    ]);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t load the project');
    fail = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(
      await screen.findByRole('heading', { level: 1, name: 'Project_1' }),
    ).toBeInTheDocument();
  });

  it('shows failed versions with Try again', async () => {
    let fail = true;
    const { user } = renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/versions'), () =>
        fail ? refusal(500, 'internal_error', 'boom') : undefined,
      ),
      ...projectHandlers(),
    ]);
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t load the versions');
    fail = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(
      await screen.findByRole('navigation', { name: 'Version history' }),
    ).toBeInTheDocument();
  });

  it('keeps the page on screen when a refetch fails', async () => {
    const { queryClient } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('region', { name: /Added scipy/ });
    vi.spyOn(console, 'error').mockImplementation(() => {});
    const { server } = await import('@/test/msw');
    server.use(
      http.get(api('/projects/p-1'), () => refusal(500, 'internal_error')),
      http.get(api('/projects/p-1/versions'), () =>
        refusal(500, 'internal_error'),
      ),
    );
    await queryClient.refetchQueries();
    expect(
      screen.getByRole('heading', { level: 1, name: 'Project_1' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('region', { name: /Added scipy/ }),
    ).toBeInTheDocument();
  });

  it('copies the path and the ID, and says when the clipboard is blocked', async () => {
    const { user } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('region', { name: /Added scipy/ });
    const write = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: write },
      configurable: true,
    });
    await user.click(screen.getByRole('button', { name: 'Copy path' }));
    expect(write).toHaveBeenCalledWith('/home/user/Project_1');
    expect((await screen.findAllByText('Path copied'))[0]).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Copy ID' }));
    expect(write).toHaveBeenCalledWith(v3.id);
    expect((await screen.findAllByText('ID copied'))[0]).toBeInTheDocument();
    write.mockRejectedValue(new Error('denied'));
    await user.click(screen.getByRole('button', { name: 'Copy path' }));
    expect(
      (await screen.findAllByText('Couldn’t copy the path'))[0],
    ).toBeInTheDocument();
    expect(
      screen.getAllByText('Your browser blocked clipboard access.')[0],
    ).toBeInTheDocument();
  });
});

describe('the versions rail', () => {
  it('searches the versions, and says when none match', async () => {
    const { user } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('region', { name: /Added scipy/ });
    const search = screen.getByRole('searchbox', { name: 'Search versions' });
    await user.type(search, 'python');
    expect(within(rail()).getAllByRole('link')).toHaveLength(1);
    await user.clear(search);
    await user.type(search, 'stable');
    expect(within(rail()).getByRole('link')).toHaveTextContent('Bumped Python');
    await user.clear(search);
    await user.type(search, 'zzz');
    expect(
      within(rail()).getByText('No versions match “zzz”.'),
    ).toBeInTheDocument();
  });

  it('hides and shows the versions, keeping the focus on the toggle', async () => {
    const { user } = renderApp('/projects/p-1', projectHandlers());
    await screen.findByRole('region', { name: /Added scipy/ });
    await user.click(screen.getByRole('button', { name: 'Hide versions' }));
    const show = screen.getByRole('button', { name: 'Show versions' });
    expect(show).toHaveAttribute('aria-expanded', 'false');
    await waitFor(() => expect(show).toHaveFocus());
    expect(
      screen.queryByRole('searchbox', { name: 'Search versions' }),
    ).not.toBeInTheDocument();
    // The collapsed rail still links to each version, by its name.
    expect(
      within(rail()).getByRole('link', {
        name: '“Bumped Python to 3.12” (e1b2049)',
      }),
    ).toBeInTheDocument();
    await user.click(show);
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Hide versions' }),
      ).toHaveFocus(),
    );
  });

  it('draws the dashed tag of a tag changed here on a version the server has', async () => {
    renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/sync'), () =>
        HttpResponse.json({
          link: { id: 'l-1' },
          state: 'in_sync',
          tags: [
            {
              name: 'stable',
              state: 'changed_here',
              version_id: v2.id,
              server_version_id: v1.id,
            },
          ],
        }),
      ),
      ...projectHandlers({
        project: { server_links: [{ id: 'l-1', active: true, status: 'ok' }] },
        versions: [
          { ...v3, sync_state: 'on_server' },
          { ...v2, sync_state: 'on_server' },
          { ...v1, sync_state: 'on_server' },
        ],
      }),
    ]);
    await screen.findByRole('region', { name: /Added scipy/ });
    const row = within(rail()).getByRole('link', { name: /Bumped Python/ });
    expect(row).toHaveTextContent('stable (differs from the server)');
  });
});
