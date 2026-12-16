// The sync controls on the project page: Push to server and its dialogs,
// Pull, the rail's banners, Unlink from server, and the gone and denied
// states, against the client API mocked with MSW.
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http, type RequestHandler } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import type { ProjectDetail, Version } from '@/api/types';
import {
  fullId,
  projectHandlers,
  resetPageState,
  v1,
  v2,
  v3,
} from '@/pages/project-detail/testing';
import { api, connection, refusal, renderApp } from '@/test/render';
import { useSyncState } from './store';

beforeEach(() => {
  resetPageState();
  useSyncState.setState({ dialogs: {}, steps: {} });
});

const toolbar = () => screen.getByRole('toolbar', { name: 'Version actions' });

const link = {
  id: 'l-1',
  active: true,
  status: 'ok' as const,
  server_project_id: 'sp-1',
  server_project_name: 'Project_1',
  server_url: 'https://nebi.example.org',
};

const linked: Partial<ProjectDetail> = {
  server_links: [link],
  sync_state: 'ahead',
};

/** A server version this machine lacks. */
const polars = {
  id: fullId('f02e77a'),
  base_version_id: v2.id,
  author: 'alex.kim',
  pushed_by: 'alex.kim',
  description: 'Added polars',
  created_at: new Date(Date.now() - 20 * 60_000).toISOString(),
};
const numpy = {
  id: fullId('8d1f3a0'),
  base_version_id: v2.id,
  author: 'priya.shah',
  pushed_by: 'priya.shah',
  description: 'Bumped numpy to 2.1',
  created_at: new Date(Date.now() - 60 * 60_000).toISOString(),
};

function job(id: string, type: string, status = 'running', extra = {}) {
  return {
    id,
    type,
    status,
    project_id: 'p-1',
    project_name: 'Project_1',
    ...extra,
  };
}

/** GET /jobs/{id} from a table the test changes. */
function jobsHandler(table: Record<string, object>): RequestHandler {
  return http.get(api('/jobs/:id'), ({ params }) =>
    table[params.id as string]
      ? HttpResponse.json(table[params.id as string])
      : refusal(404, 'unknown_job'),
  );
}

const connected = http.get(api('/server'), () =>
  HttpResponse.json({ connection, linked_projects: 1 }),
);

/** The sync state, for GET and for the refresh the page makes on open. */
function syncHandlers(sync: object): RequestHandler[] {
  return [
    http.get(api('/projects/p-1/sync'), () => HttpResponse.json(sync)),
    http.post(api('/projects/p-1/sync/refresh'), () => HttpResponse.json(sync)),
  ];
}

const inSync = { link, state: 'ahead', unpushed: 1, missing: [], tags: [] };

async function open(
  handlers: RequestHandler[],
  options: {
    project?: Partial<ProjectDetail>;
    versions?: Version[];
    path?: string;
  } = {},
) {
  const view = renderApp(options.path ?? '/projects/p-1', [
    ...handlers,
    ...projectHandlers({
      project: options.project ?? linked,
      versions: options.versions ?? [
        { ...v3, sync_state: 'ready_to_push' },
        { ...v2, sync_state: 'on_server' },
        { ...v1, sync_state: 'on_server' },
      ],
    }),
  ]);
  await screen.findByRole(
    'toolbar',
    { name: 'Version actions' },
    { timeout: 5000 },
  );
  return view;
}

describe('push', () => {
  it('pushes an unpushed version and says it is in sync', async () => {
    const table: Record<string, object> = {};
    let body: unknown;
    const { user } = await open([
      connected,
      ...syncHandlers(inSync),
      http.post(api('/projects/p-1/push/check'), () =>
        HttpResponse.json({
          creates_project: false,
          versions: [v3.id],
          tag_changes: [],
          tag_conflicts: [],
          missing: [],
        }),
      ),
      http.post(api('/projects/p-1/push'), async ({ request }) => {
        body = await request.json();
        table['job-p'] = job('job-p', 'push');
        return HttpResponse.json({ job: table['job-p'] }, { status: 202 });
      }),
      jobsHandler(table),
    ]);
    const push = within(toolbar()).getByRole('button', {
      name: 'Push to server',
    });
    await user.click(push);
    await waitFor(() => expect(body).toEqual({ version_id: v3.id }));
    expect(
      await within(toolbar()).findByRole('button', { name: /Pushing…/ }),
    ).toBeInTheDocument();
    table['job-p'] = job('job-p', 'push', 'completed', {
      result: { push: { created_project: false, pushed: [v3.id], tags: [] } },
    });
    expect(
      await screen.findByText('Version pushed', {}, { timeout: 5000 }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        '“Added scipy for the new solver” (7f3d2b1). This machine and the server are in sync.',
      ),
    ).toBeInTheDocument();
  }, 15000);

  it('says what the push takes with it, and pushes tag changes alone', async () => {
    const table: Record<string, object> = {};
    const { user } = await open(
      [
        connected,
        ...syncHandlers({
          link,
          state: 'in_sync',
          missing: [],
          tags: [
            {
              name: 'stable',
              state: 'changed_here',
              version_id: v1.id,
              server_version_id: v2.id,
            },
          ],
        }),
        http.post(api('/projects/p-1/push/check'), () =>
          HttpResponse.json({ creates_project: false, missing: [] }),
        ),
        http.post(api('/projects/p-1/push'), () => {
          table['job-t'] = job('job-t', 'push', 'completed', {
            result: { push: { pushed: [], tags: [{ name: 'stable' }] } },
          });
          return HttpResponse.json({ job: table['job-t'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      {
        project: { ...linked, sync_state: 'in_sync' },
        versions: [
          { ...v3, sync_state: 'on_server' },
          { ...v2, sync_state: 'on_server' },
          { ...v1, sync_state: 'on_server' },
        ],
      },
    );
    const push = within(toolbar()).getByRole('button', {
      name: 'Push to server',
    });
    await user.hover(push);
    expect(
      await screen.findByText('Pushes your tag changes'),
    ).toBeInTheDocument();
    await user.click(push);
    expect(
      await screen.findByText('Tags pushed', {}, { timeout: 5000 }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('This machine and the server are in sync.'),
    ).toBeInTheDocument();
  }, 15000);

  it('says a push takes the unpushed versions before it', async () => {
    const { user } = await open([connected, ...syncHandlers(inSync)], {
      path: `/projects/p-1/versions/${v3.id}`,
      versions: [
        { ...v3, sync_state: 'ready_to_push' },
        { ...v2, sync_state: 'ready_to_push' },
        { ...v1, sync_state: 'on_server' },
      ],
    });
    await user.hover(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    expect(
      await screen.findByText('Pushes this version and the one before it'),
    ).toBeInTheDocument();
  });

  it('is disabled with the reason when the server can’t be reached', async () => {
    const { user } = await open([
      http.get(api('/server'), () =>
        HttpResponse.json({
          connection: {
            ...connection,
            unreachable_since: '2026-12-15T09:00:00Z',
          },
        }),
      ),
      ...syncHandlers(inSync),
    ]);
    const push = within(toolbar()).getByRole('button', {
      name: 'Push to server',
    });
    expect(push).toBeDisabled();
    await user.hover(push.parentElement as HTMLElement);
    expect(
      await screen.findByText(
        'The server isn’t answering. Check your network, then try again.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Pull' })).toBeDisabled();
  });

  it('shows a refused check in a toast', async () => {
    const { user } = await open([
      connected,
      ...syncHandlers(inSync),
      http.post(api('/projects/p-1/push/check'), () =>
        refusal(409, 'server_denied'),
      ),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    expect(
      (await screen.findAllByText('Couldn’t push'))[0],
    ).toBeInTheDocument();
    expect(
      screen.getAllByText(
        'You don’t have access to this project on the server.',
      )[0],
    ).toBeInTheDocument();
  });
});

describe('the first push', () => {
  const unlinked: Partial<ProjectDetail> = {
    name: 'sandbox',
    server_links: [],
    sync_state: 'not_linked',
  };
  const local = [v3, v2, v1].map((v) => ({ ...v, sync_state: undefined }));
  const check = http.post(api('/projects/p-1/push/check'), () =>
    HttpResponse.json({
      creates_project: true,
      versions: [v1.id, v2.id, v3.id],
    }),
  );
  const serverProjects = http.get(api('/server/projects'), () =>
    HttpResponse.json({ projects: [{ id: 'sp-9', name: 'taken-name' }] }),
  );

  it('asks for the name on the server, refuses an empty or taken one, then creates it', async () => {
    const table: Record<string, object> = {};
    let body: unknown;
    const { user } = await open(
      [
        connected,
        check,
        serverProjects,
        http.post(api('/projects/p-1/push'), async ({ request }) => {
          body = await request.json();
          table['job-f'] = job('job-f', 'push', 'completed', {
            result: {
              push: { created_project: true, pushed: [v1.id, v2.id, v3.id] },
            },
          });
          return HttpResponse.json({ job: table['job-f'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      { project: unlinked, versions: local },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Create this project on the server?',
    });
    const name = within(dialog).getByLabelText('Name on the server');
    expect(name).toHaveValue('sandbox');
    expect(
      within(dialog).getByText('The name on this machine doesn’t change.'),
    ).toBeInTheDocument();
    expect(dialog).toHaveTextContent(
      'This creates the project on the server with all its versions. You’ll be the owner. Only you and server admins can see it until you share it.',
    );
    await user.clear(name);
    expect(within(dialog).getByText('Enter a name.')).toBeInTheDocument();
    expect(
      within(dialog).getByRole('button', { name: 'Create and push' }),
    ).toBeDisabled();
    await user.type(name, 'taken-name');
    await user.click(
      within(dialog).getByRole('button', { name: 'Create and push' }),
    );
    expect(
      within(dialog).getByText('This name is already taken on the server.'),
    ).toBeInTheDocument();
    expect(name).toHaveAttribute('aria-invalid', 'true');
    await user.clear(name);
    await user.type(name, 'sandbox-2');
    await user.click(
      within(dialog).getByRole('button', { name: 'Create and push' }),
    );
    await waitFor(() =>
      expect(body).toEqual({ version_id: v3.id, server_name: 'sandbox-2' }),
    );
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
    expect(
      await screen.findByText(
        'Project created on the server',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('sandbox-2 · 3 versions')).toBeInTheDocument();
  }, 15000);

  it('asks again when the server answers that the name is taken', async () => {
    const table: Record<string, object> = {};
    const { user } = await open(
      [
        connected,
        check,
        serverProjects,
        http.post(api('/projects/p-1/push'), () => {
          table['job-n'] = job('job-n', 'push', 'failed', {
            error_code: 'server_name_taken',
            error: 'taken',
          });
          return HttpResponse.json({ job: table['job-n'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      { project: unlinked, versions: local },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Create this project on the server?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Create and push' }),
    );
    const again = await screen.findByRole(
      'dialog',
      { name: 'Create this project on the server?' },
      { timeout: 5000 },
    );
    expect(
      await within(again).findByText(
        'This name is already taken on the server.',
      ),
    ).toBeInTheDocument();
    expect(within(again).getByLabelText('Name on the server')).toHaveValue(
      'sandbox',
    );
    // The field says it, and only the field (c44): no failed-job toast.
    expect(
      within(again).getByRole('button', { name: 'Create and push' }),
    ).toBeDisabled();
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    await waitFor(() =>
      expect(
        notifications.querySelector('[data-slot="toast"]:not([hidden])'),
      ).toBeNull(),
    );
    expect(screen.queryByText('Couldn’t push')).toBeNull();
    expect(
      screen.queryByText(
        'A project with that name already exists on the server.',
      ),
    ).toBeNull();
  }, 15000);

  it('still reports a push that fails for another reason after a first-push name', async () => {
    const table: Record<string, object> = {};
    const { user } = await open(
      [
        connected,
        check,
        serverProjects,
        http.post(api('/projects/p-1/push'), () => {
          table['job-x'] = job('job-x', 'push', 'failed', {
            error_code: 'server_unreachable',
            error: 'dial tcp: refused',
          });
          return HttpResponse.json({ job: table['job-x'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      { project: unlinked, versions: local },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Create this project on the server?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Create and push' }),
    );
    // (The toast and its announcement both carry the title.)
    expect(
      (await screen.findAllByText('Couldn’t push', {}, { timeout: 5000 }))[0],
    ).toBeInTheDocument();
    expect(screen.queryByText('dial tcp: refused')).toBeNull();
  }, 15000);

  it('shows a name the API refuses at the field', async () => {
    const { user } = await open(
      [
        connected,
        check,
        serverProjects,
        http.post(api('/projects/p-1/push'), () =>
          refusal(422, 'invalid_name', 'bad name'),
        ),
      ],
      { project: unlinked, versions: local },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Create this project on the server?',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Create and push' }),
    );
    expect(
      await within(dialog).findByText(
        'Use letters, numbers, hyphens, underscores or dots.',
      ),
    ).toBeInTheDocument();
  });

  it('is disabled with the reason when no server is connected', async () => {
    const { user } = await open([], { project: unlinked, versions: local });
    const push = within(toolbar()).getByRole('button', {
      name: 'Push to server',
    });
    expect(push).toBeDisabled();
    await user.hover(push.parentElement as HTMLElement);
    expect(
      await screen.findByText('Connect to a server first.'),
    ).toBeInTheDocument();
  });
});

describe('pull', () => {
  it('pulls and names the version that came', async () => {
    const table: Record<string, object> = {};
    let pulled: unknown;
    const { user } = await open(
      [
        connected,
        ...syncHandlers({
          link,
          state: 'behind',
          missing: [polars],
          tags: [],
        }),
        http.post(api('/projects/p-1/pull'), async ({ request }) => {
          pulled = await request.json();
          table['job-l'] = job('job-l', 'pull', 'completed', {
            result: { pull: { pulled: [polars.id], tags: [] } },
          });
          return HttpResponse.json({ job: table['job-l'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      { project: { ...linked, sync_state: 'behind' } },
    );
    await user.click(screen.getByRole('button', { name: 'Pull' }));
    await waitFor(() => expect(pulled).toEqual({}));
    expect(
      await screen.findByText('New version pulled', {}, { timeout: 5000 }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('“Added polars” (f02e77a). Nothing was installed.'),
    ).toBeInTheDocument();
  }, 15000);

  it('says when the server has nothing new', async () => {
    const table: Record<string, object> = {};
    const { user } = await open([
      connected,
      ...syncHandlers(inSync),
      http.post(api('/projects/p-1/pull'), () => {
        table['job-l'] = job('job-l', 'pull', 'completed', {
          result: { pull: { pulled: [], tags: [] } },
        });
        return HttpResponse.json({ job: table['job-l'] }, { status: 202 });
      }),
      jobsHandler(table),
    ]);
    await user.click(screen.getByRole('button', { name: 'Pull' }));
    expect(
      await screen.findByText(
        'No new versions on the server',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText('This project already has every version.'),
    ).toBeInTheDocument();
  }, 15000);

  it('asks about tags that differ, with Use the server’s selected', async () => {
    const table: Record<string, object> = {};
    let pulled: unknown;
    const tag = {
      name: 'stable',
      state: 'conflict',
      version_id: v1.id,
      server_version_id: v2.id,
    };
    const { user } = await open([
      connected,
      ...syncHandlers({ ...inSync, tags: [tag] }),
      http.post(api('/projects/p-1/pull'), async ({ request }) => {
        pulled = await request.json();
        table['job-l'] = job('job-l', 'pull', 'completed', {
          result: {
            pull: { pulled: [], tags: [{ name: 'stable', version_id: v2.id }] },
          },
        });
        return HttpResponse.json({ job: table['job-l'] }, { status: 202 });
      }),
      jobsHandler(table),
    ]);
    await user.click(screen.getByRole('button', { name: 'Pull' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Tags differ from the server',
    });
    expect(
      within(dialog).getByRole('radio', { name: 'Use the server’s' }),
    ).toBeChecked();
    await user.click(
      within(dialog).getByRole('button', { name: 'Use the server’s tags' }),
    );
    await waitFor(() =>
      expect(pulled).toEqual({
        reset_tags_seen: [
          { name: 'stable', version_id: v1.id, server_version_id: v2.id },
        ],
      }),
    );
    expect(
      await screen.findByText(
        'Tag updated from the server',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Versions didn’t change.')).toBeInTheDocument();
  }, 15000);
});

describe('versions that split', () => {
  const diverged = {
    link,
    state: 'diverged',
    unpushed: 1,
    missing: [numpy, polars],
    tags: [],
  };
  const versions: Version[] = [
    { ...v3, sync_state: 'needs_rebase' },
    { ...polars, project_id: 'p-1', sync_state: 'server_only', tags: [] },
    { ...numpy, project_id: 'p-1', sync_state: 'server_only', tags: [] },
    { ...v2, sync_state: 'on_server' },
    { ...v1, sync_state: 'on_server' },
  ];

  it('shows the banner, disables Pull, and keeps mine from Choose', async () => {
    const table: Record<string, object> = {};
    let rebased = false;
    const { user } = await open(
      [
        connected,
        ...syncHandlers(diverged),
        http.post(api('/projects/p-1/rebase'), () => {
          rebased = true;
          table['job-r'] = job('job-r', 'rebase', 'completed', {
            result: {
              rebase: {
                rebased: [{ old_id: v3.id, new_id: fullId('a91c04e') }],
              },
            },
          });
          return HttpResponse.json({ job: table['job-r'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      { project: { ...linked, sync_state: 'diverged' }, versions },
    );
    const pull = screen.getByRole('button', { name: 'Pull' });
    expect(pull).toBeDisabled();
    await user.hover(pull.parentElement as HTMLElement);
    expect(
      await screen.findByText(
        'Nothing is pulled while your versions differ from the server. Choose what to do with them first.',
      ),
    ).toBeInTheDocument();
    const banner = screen.getByRole('alert');
    expect(banner).toHaveTextContent(
      'New versions on the serverChoose what to do with your unpushed versions before pushing them.',
    );
    await user.click(within(banner).getByRole('button', { name: 'Choose' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'New versions on the server',
    });
    const list = within(dialog).getByRole('list', { name: '2 versions' });
    const rows = within(list).getAllByRole('listitem');
    // Newest first.
    expect(rows[0]).toHaveTextContent('Added polars');
    expect(rows[0]).toHaveTextContent('alex.kim · 20 min ago');
    expect(rows[1]).toHaveTextContent('Bumped numpy to 2.1');
    expect(
      within(dialog).getByRole('radio', { name: 'Keep mine' }),
    ).toBeChecked();
    expect(dialog).toHaveTextContent(
      'Your versions become the latest. The server’s versions stay, but their changes aren’t in yours. Nothing is pushed yet.',
    );
    expect(dialog).toHaveTextContent(
      'Your version is deleted from this machine, including the installed one. Nothing is installed afterwards.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Keep mine' }));
    await waitFor(() => expect(rebased).toBe(true));
    expect(
      await screen.findByText(
        'Your version is the latest',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Push when you’re ready.')).toBeInTheDocument();
  }, 15000);

  it('keeps mine and pushes from Push to server', async () => {
    const table: Record<string, object> = {};
    let pushed: unknown;
    const newId = fullId('a91c04e');
    const { user, router } = await open(
      [
        connected,
        ...syncHandlers(diverged),
        http.post(api('/projects/p-1/push/check'), () =>
          HttpResponse.json({
            creates_project: false,
            missing: [numpy, polars],
          }),
        ),
        http.post(api('/projects/p-1/rebase'), () => {
          table['job-r'] = job('job-r', 'rebase', 'completed', {
            result: { rebase: { rebased: [{ old_id: v3.id, new_id: newId }] } },
          });
          return HttpResponse.json({ job: table['job-r'] }, { status: 202 });
        }),
        http.post(api('/projects/p-1/push'), async ({ request }) => {
          pushed = await request.json();
          table['job-p'] = job('job-p', 'push', 'completed', {
            result: { push: { pushed: [newId] } },
          });
          return HttpResponse.json({ job: table['job-p'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      {
        project: { ...linked, sync_state: 'diverged' },
        versions,
        path: `/projects/p-1/versions/${v3.id}`,
      },
    );
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'New versions on the server',
    });
    expect(dialog).toHaveTextContent(
      'Your versions are pushed and become the latest.',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Keep mine and push' }),
    );
    await waitFor(() => expect(pushed).toEqual({ version_id: newId }), {
      timeout: 5000,
    });
    expect(router.state.location.pathname).toBe(
      `/projects/p-1/versions/${newId}`,
    );
    expect(
      await screen.findByText(
        'It’s now the latest on the server.',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
  }, 15000);

  it('uses the server’s versions, uninstalling the installed one first, in one toast (x41)', async () => {
    const table: Record<string, object> = {};
    const calls: string[] = [];
    let reset: unknown;
    const { user } = await open(
      [
        connected,
        ...syncHandlers(diverged),
        http.post(api('/projects/p-1/uninstall'), () => {
          calls.push('uninstall');
          // Running until the test ends it, to read the toast meanwhile.
          table['job-u'] = job('job-u', 'uninstall', 'running');
          return HttpResponse.json({ job: table['job-u'] }, { status: 202 });
        }),
        http.post(api('/projects/p-1/reset-to-server'), async ({ request }) => {
          calls.push('reset');
          reset = await request.json();
          table['job-s'] = job('job-s', 'reset_to_server', 'running');
          return HttpResponse.json({ job: table['job-s'] }, { status: 202 });
        }),
        jobsHandler(table),
      ],
      {
        project: { ...linked, sync_state: 'diverged' },
        versions: versions.map((v) =>
          v.id === v3.id ? { ...v, installed: true } : v,
        ),
      },
    );
    const toasts = () =>
      Array.from(
        screen
          .getByRole('region', { name: 'Notifications' })
          .querySelectorAll('[data-slot="toast"]'),
      ).filter((t) => !t.hasAttribute('hidden'));
    await user.click(
      within(screen.getByRole('alert')).getByRole('button', { name: 'Choose' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'New versions on the server',
    });
    await user.click(
      within(dialog).getByRole('radio', { name: 'Use the server’s' }),
    );
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Delete mine and use the server’s',
      }),
    );
    // One loading toast: the prototype's title and its warning before the
    // fact, while the uninstall runs.
    expect(
      await screen.findByText('Deleting your version…', {}, { timeout: 5000 }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('The installed version is uninstalled first.'),
    ).toBeInTheDocument();
    expect(toasts()).toHaveLength(1);
    expect(calls).toEqual(['uninstall']);

    // The uninstall ends: no toast of its own, the reset carries on in it.
    table['job-u'] = job('job-u', 'uninstall', 'completed');
    await waitFor(() => expect(calls).toEqual(['uninstall', 'reset']), {
      timeout: 5000,
    });
    expect(reset).toEqual({ unpushed_version_ids: [v3.id] });
    expect(screen.getByText('Deleting your version…')).toBeInTheDocument();
    expect(
      screen.getByText('The installed version is uninstalled first.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Version uninstalled')).toBeNull();
    expect(toasts()).toHaveLength(1);

    table['job-s'] = job('job-s', 'reset_to_server', 'completed');
    expect(
      await screen.findByText('Version deleted', {}, { timeout: 5000 }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Nothing is installed for this project.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Version uninstalled')).toBeNull();
    expect(
      screen.queryByText('The installed version is uninstalled first.'),
    ).toBeNull();
    expect(toasts()).toHaveLength(1);
  }, 20000);

  it('opens the dialog when the push job is refused as not latest', async () => {
    const table: Record<string, object> = {};
    const { user } = await open([
      connected,
      ...syncHandlers(inSync),
      http.post(api('/projects/p-1/push/check'), () =>
        HttpResponse.json({ creates_project: false, missing: [] }),
      ),
      http.post(api('/projects/p-1/push'), () => {
        table['job-p'] = job('job-p', 'push', 'failed', {
          error_code: 'not_latest',
          error_details: { missing: [polars], missing_count: 1 },
        });
        return HttpResponse.json({ job: table['job-p'] }, { status: 202 });
      }),
      jobsHandler(table),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole(
      'dialog',
      { name: 'New versions on the server' },
      { timeout: 5000 },
    );
    expect(
      within(dialog).getByRole('list', { name: '1 version' }),
    ).toHaveTextContent('Added polars');
    expect(
      within(dialog).getByRole('button', { name: 'Keep mine and push' }),
    ).toBeInTheDocument();
  }, 15000);
});

describe('tags that differ', () => {
  const conflict = {
    name: 'stable',
    state: 'conflict',
    version_id: v1.id,
    server_version_id: v2.id,
  };

  it('shows the banner and dashed tag; Keep mine sends nothing and the banner stays', async () => {
    const { user } = await open(
      [
        connected,
        ...syncHandlers({ ...inSync, state: 'in_sync', tags: [conflict] }),
      ],
      {
        path: `/projects/p-1/versions/${v1.id}`,
        versions: [
          { ...v3, sync_state: 'on_server' },
          { ...v2, sync_state: 'on_server', tags: [] },
          { ...v1, sync_state: 'on_server', tags: ['stable'] },
        ],
      },
    );
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent(
      'Tags differ from the serverChoose which tags to keep.',
    );
    await user.click(within(banner).getByRole('button', { name: 'Choose' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Tags differ from the server',
    });
    expect(dialog).toHaveTextContent(
      'These tags changed on the server since your last sync.',
    );
    const row = within(
      within(dialog).getByRole('list', { name: '1 tag' }),
    ).getByRole('listitem');
    expect(row).toHaveTextContent('stable');
    expect(row).toHaveTextContent('ServerBumped Python to 3.12e1b2049');
    expect(row).toHaveTextContent('YoursInitial project creationc73e19a');
    expect(dialog).toHaveTextContent(
      'To keep some of each, cancel and edit the tags on this machine.',
    );
    await user.click(within(dialog).getByRole('radio', { name: 'Keep mine' }));
    expect(dialog).toHaveTextContent(
      'Your tags stay on this machine. Your next push replaces the server’s.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Keep mine' }));
    expect(
      await screen.findByText('Your tags stay on this machine'),
    ).toBeInTheDocument();
    expect(screen.getByText('Your next push asks again.')).toBeInTheDocument();
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Tags differ from the server',
    );
  });

  it('asks before a push over a tag that moved on the server, then pushes my tags', async () => {
    const table: Record<string, object> = {};
    let pushed: unknown;
    const { user } = await open([
      connected,
      ...syncHandlers(inSync),
      http.post(api('/projects/p-1/push/check'), () =>
        HttpResponse.json({
          creates_project: false,
          missing: [],
          tag_conflicts: [{ ...conflict, version_id: v3.id }],
        }),
      ),
      http.post(api('/projects/p-1/push'), async ({ request }) => {
        pushed = await request.json();
        table['job-p'] = job('job-p', 'push', 'completed', {
          result: { push: { pushed: [v3.id] } },
        });
        return HttpResponse.json({ job: table['job-p'] }, { status: 202 });
      }),
      jobsHandler(table),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Tags differ from the server',
    });
    expect(
      within(dialog).getByRole('radio', { name: 'Keep mine' }),
    ).toBeChecked();
    expect(dialog).toHaveTextContent('· Not pushed');
    expect(dialog).toHaveTextContent(
      'Your tags replace the server’s. Anyone who installs stable gets your version.',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Push my tags' }),
    );
    await waitFor(() =>
      expect(pushed).toEqual({
        version_id: v3.id,
        overwrite_tags_seen: [
          { name: 'stable', version_id: v3.id, server_version_id: v2.id },
        ],
      }),
    );
  });

  it('opens the dialog when the push job is refused for a tag', async () => {
    const table: Record<string, object> = {};
    const { user } = await open([
      connected,
      ...syncHandlers(inSync),
      http.post(api('/projects/p-1/push/check'), () =>
        HttpResponse.json({ creates_project: false, missing: [] }),
      ),
      http.post(api('/projects/p-1/push'), () => {
        table['job-p'] = job('job-p', 'push', 'failed', {
          error_code: 'tag_conflict',
          error_details: { tags: [conflict] },
        });
        return HttpResponse.json({ job: table['job-p'] }, { status: 202 });
      }),
      jobsHandler(table),
    ]);
    await user.click(
      within(toolbar()).getByRole('button', { name: 'Push to server' }),
    );
    const dialog = await screen.findByRole(
      'dialog',
      { name: 'Tags differ from the server' },
      { timeout: 5000 },
    );
    expect(
      within(dialog).getByRole('button', { name: 'Push my tags' }),
    ).toBeInTheDocument();
  }, 15000);
});

describe('the link', () => {
  it('unlinks from the server', async () => {
    let removed = false;
    const { user } = await open([
      ...syncHandlers(inSync),
      http.delete(api('/projects/p-1/server-links/l-1'), () => {
        removed = true;
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    await user.click(
      screen.getByRole('button', { name: 'Unlink from server' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Unlink Project_1 from the server?',
    });
    expect(dialog).toHaveTextContent(
      'The project stops syncing with nebi.example.org, and its next push creates a new project on the server.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }));
    await waitFor(() => expect(removed).toBe(true));
    await waitFor(() => expect(dialog).not.toBeInTheDocument());
  });

  it.each([
    [
      'gone',
      'Deleted on the server',
      'Project_1 was deleted on the server. Versions on this machine are kept.',
      'This project was deleted from the server.',
    ],
    [
      'denied',
      'Access removed',
      'You no longer have access to Project_1 on the server. Versions on this machine are kept.',
      'You don’t have access to this project on the server.',
    ],
  ])(
    'says when the server project is %s, and opens the link details',
    async (state, title, text, reason) => {
      const { user } = await open(
        [
          connected,
          ...syncHandlers({
            link: { ...link, status: state },
            state,
            missing: [],
            tags: [],
          }),
          http.get(api('/projects/p-1/server-links'), () =>
            HttpResponse.json({
              server_links: [
                { ...link, status: state, status_at: '2026-12-15T09:00:00Z' },
              ],
            }),
          ),
        ],
        {
          project: {
            ...linked,
            sync_state: state as ProjectDetail['sync_state'],
            server_links: [{ ...link, status: state as 'gone' }],
          },
        },
      );
      const banner = await screen.findByRole('alert');
      expect(banner).toHaveTextContent(`${title}${text}`);
      const pull = screen.getByRole('button', { name: 'Pull' });
      expect(pull).toBeDisabled();
      expect(
        within(toolbar()).getByRole('button', { name: 'Push to server' }),
      ).toBeDisabled();
      await user.hover(pull.parentElement as HTMLElement);
      expect(await screen.findByText(reason)).toBeInTheDocument();
      await user.click(within(banner).getByRole('button', { name: 'Details' }));
      const dialog = await screen.findByRole('dialog', { name: 'Server link' });
      expect(
        await within(dialog).findByText(
          state === 'gone'
            ? /^Deleted on the server since/
            : /^Access removed since/,
        ),
      ).toBeInTheDocument();
    },
  );
});
