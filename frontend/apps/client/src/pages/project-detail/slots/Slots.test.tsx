// The placeholders of the slots the other parts fill: each shows the
// prototype's control disabled where the prototype shows it, or nothing.
import { screen, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { api, renderApp } from '@/test/render';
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
  it('explains a disabled Share on a project with no server link', async () => {
    const { user } = await open(projectHandlers());
    const share = screen.getByRole('button', { name: 'Share' });
    expect(share).toBeDisabled();
    await user.hover(share.parentElement as HTMLElement);
    expect(
      await screen.findByText('Push this project to the server to share it.'),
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
