// The slots the other parts fill: a placeholder shows the prototype's
// control disabled where the prototype shows it, or nothing; a filled slot
// shows its part's control in the place the page gives it.
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { api, connection, renderApp } from '@/test/render';
import { projectHandlers, resetPageState, v1, v2, v3 } from '../testing';

beforeEach(resetPageState);

async function open(handlers: Parameters<typeof renderApp>[1]) {
  const view = renderApp('/projects/p-1', handlers);
  const details = await screen.findByRole(
    'region',
    { name: /Added scipy/ },
    { timeout: 5000 },
  );
  return { ...view, details };
}

describe('the slots', () => {
  it('shows where a version is published, in its row and its details', async () => {
    const { details } = await open(
      projectHandlers({
        publications: [
          {
            id: 'pub-1',
            version_id: v3.id,
            registry_id: 'r-ghcr',
            host: 'ghcr.io',
            repository: 'example-org/project_1',
            tag: 'stable',
            status: 'published',
          },
        ],
      }),
    );
    expect(await within(details).findByText('Published')).toBeInTheDocument();
    expect(details).toHaveTextContent(
      'Published to ghcr.io/example-org/project_1:stable',
    );
    const rows = within(
      screen.getByRole('navigation', { name: 'Version history' }),
    ).getAllByRole('link');
    expect(within(rows[0]).getByText('Published')).toBeInTheDocument();
    expect(within(rows[1]).queryByText('Published')).not.toBeInTheDocument();
  });

  it('says under the toolbar that a publish failed', async () => {
    const { details } = await open(
      projectHandlers({
        publications: [
          {
            id: 'pub-1',
            version_id: v3.id,
            registry_id: 'r-ghcr',
            host: 'ghcr.io',
            repository: 'example-org/project_1',
            tag: 'stable',
            status: 'failed',
            error_code: 'registry_unreachable',
          },
        ],
      }),
    );
    const alert = await within(details).findByRole('alert');
    expect(alert).toHaveTextContent('ghcr.io');
    expect(
      within(alert).getByRole('button', { name: /Try again/ }),
    ).toBeInTheDocument();
  });

  it('explains a disabled Share on a project with no server link', async () => {
    const { user } = await open(projectHandlers());
    const share = screen.getByRole('button', { name: 'Share' });
    expect(share).toBeDisabled();
    await user.hover(share.parentElement as HTMLElement);
    expect(
      await screen.findByText('Push this project to the server to share it.'),
    ).toBeInTheDocument();
  });

  it('opens Manage access from Share on a linked project', async () => {
    const { user } = await open([
      http.get(api('/server'), () =>
        HttpResponse.json({ connection, linked_projects: 1 }),
      ),
      http.get(api('/projects/p-1/sync'), () =>
        HttpResponse.json({ link: { id: 'l-1' }, state: 'in_sync', tags: [] }),
      ),
      http.get(api('/projects/p-1/access'), () =>
        HttpResponse.json({
          server_project_id: 'sp-1',
          role: 'owner',
          can_manage: true,
          shares: [
            {
              subject: { kind: 'user', id: 'u-jordan', name: 'jordan.lee' },
              role: 'owner',
            },
          ],
        }),
      ),
      ...projectHandlers({
        project: { server_links: [{ id: 'l-1', active: true, status: 'ok' }] },
      }),
    ]);
    const share = screen.getByRole('button', { name: 'Share' });
    await waitFor(() => expect(share).toBeEnabled());
    await user.click(share);
    const dialog = await screen.findByRole('dialog', {
      name: 'Share Project_1',
    });
    expect(
      await within(dialog).findByText('jordan.lee (you)'),
    ).toBeInTheDocument();
  });

  it('explains a disabled Compare on a project with one version', async () => {
    const { user } = await open(projectHandlers({ versions: [v3] }));
    const compare = screen.getByRole('button', { name: 'Compare' });
    expect(compare).toBeDisabled();
    await user.hover(compare.parentElement as HTMLElement);
    expect(
      await screen.findByText('There’s only one version.'),
    ).toBeInTheDocument();
  });

  it('opens Compare from the selected version', async () => {
    const { user, router, details } = await open(projectHandlers());
    await user.click(within(details).getByRole('button', { name: 'Compare' }));
    expect(router.state.location.pathname).toBe('/projects/p-1/compare');
    expect(router.state.location.search).toBe(`?from=${v3.id}`);
  });

  it('shows no Push to server on a version the server has', async () => {
    const { details } = await open([
      http.get(api('/projects/p-1/sync'), () =>
        HttpResponse.json({ link: { id: 'l-1' }, state: 'in_sync', tags: [] }),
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
    expect(
      within(details).queryByRole('button', { name: 'Push to server' }),
    ).not.toBeInTheDocument();
    expect(within(details).getByText('On the server')).toBeInTheDocument();
  });
});
