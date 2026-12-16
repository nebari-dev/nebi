import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import type { Schemas } from '@/api/types';
import { signedIn } from '@/pages/server/testData';
import { server } from '@/test/msw';
import { api, refusal, withQueryClient } from '@/test/render';
import { syncText } from './format';
import { ServerLinkDetails } from './ServerLinkDetails';

type ServerLink = Schemas['api.ServerLink'];

const link: ServerLink = {
  id: 'link-1',
  active: true,
  server_url: 'https://nebi.openteams.ai',
  server_project_id: 'sp-p1',
  server_project_name: 'Project_1',
  role: 'owner',
  owners: [
    { kind: 'user', id: 'u-sam.garcia', name: 'sam.garcia' },
    { kind: 'group', id: 'g-ml', name: 'ml-platform' },
  ],
  server_versions: 6,
  status: 'ok',
  synced_at: new Date(Date.now() - 5 * 60_000).toISOString(),
  sync: { state: 'ahead', unpushed: 1, missing: 0 },
};

function renderDetails(links: ServerLink[], remove = () => true) {
  const calls = { removed: [] as string[] };
  server.use(
    http.get(api('/server'), () =>
      HttpResponse.json({ connection: signedIn, linked_projects: 1 }),
    ),
    http.get(api('/projects/p-1'), () =>
      HttpResponse.json({ id: 'p-1', name: 'Project_1', state: 'installed' }),
    ),
    http.get(api('/projects/p-1/server-links'), () =>
      HttpResponse.json({ server_links: links }),
    ),
    http.delete(api('/projects/p-1/server-links/:linkId'), ({ params }) => {
      if (!remove()) return refusal(409, 'project_busy');
      calls.removed.push(String(params.linkId));
      links = links.filter((l) => l.id !== params.linkId);
      return new HttpResponse(null, { status: 204 });
    }),
  );
  const user = userEvent.setup();
  render(<ServerLinkDetails projectId="p-1" />, { wrapper: withQueryClient() });
  return { user, calls };
}

describe('syncText', () => {
  it('says where the project is against the server', () => {
    expect(syncText({ state: 'in_sync' })).toBe('In sync');
    expect(syncText({ state: 'ahead', unpushed: 2 })).toBe(
      '2 versions not pushed',
    );
    expect(syncText({ state: 'behind', missing: 1 })).toBe(
      '1 new version on the server',
    );
    expect(syncText({ state: 'diverged', unpushed: 1, missing: 3 })).toBe(
      'Out of sync: 1 version not pushed, 3 new versions on the server',
    );
    expect(syncText({ state: 'in_sync', tags_not_in_sync: 2 })).toBe(
      'In sync. 2 tags differ',
    );
  });
});

describe('ServerLinkDetails', () => {
  it('shows the link: server, status, role, owners, last read, versions', async () => {
    renderDetails([link]);
    const section = await screen.findByRole('region', {
      name: 'Project_1 on nebi.openteams.ai',
    });
    const facts = Object.fromEntries(
      within(section)
        .getAllByRole('term')
        .map((term) => [
          term.textContent,
          term.nextElementSibling?.textContent,
        ]),
    );
    expect(facts).toEqual({
      Server: 'nebi.openteams.ai',
      Status: '1 version not pushed',
      'Your role': 'Owner',
      Owners: 'sam.garcia (you), ml-platform (group)',
      'Last synced': '5 minutes ago',
      'Versions on the server': '6',
    });
  });

  it('says when the server project is gone or no longer shared', async () => {
    renderDetails([
      {
        ...link,
        status: 'gone',
        status_at: new Date().toISOString(),
        owners: undefined,
        role: undefined,
      },
    ]);
    const section = await screen.findByRole('region', {
      name: 'Project_1 on nebi.openteams.ai',
    });
    expect(section).toHaveTextContent(/Deleted on the server since/);
  });

  it('says when the project is on no server', async () => {
    renderDetails([]);
    expect(
      await screen.findByText('This project isn’t on a server.'),
    ).toBeInTheDocument();
  });

  it('unlinks after asking', async () => {
    const { user, calls } = renderDetails([link]);
    await user.click(
      await screen.findByRole('button', { name: 'Unlink from server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Unlink Project_1 from the server?',
    });
    expect(dialog).toHaveTextContent(
      'Versions and files on this machine are kept.',
    );
    expect(dialog).toHaveTextContent(
      'The project stops syncing with nebi.openteams.ai, and its next push creates a new project on the server.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    await waitFor(() => expect(calls.removed).toEqual(['link-1']));
    expect(
      await screen.findByText('This project isn’t on a server.'),
    ).toBeInTheDocument();
  });

  it('says why an unlink was refused', async () => {
    const { user } = renderDetails([link], () => false);
    await user.click(
      await screen.findByRole('button', { name: 'Unlink from server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Unlink Project_1 from the server?',
    });
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    expect(
      await within(dialog).findByText('Couldn’t unlink Project_1'),
    ).toBeInTheDocument();
  });
});
