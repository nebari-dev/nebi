import { screen, waitFor, within } from '@testing-library/react';
import { delay, HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { api, refusal, renderApp } from '@/test/render';
import {
  project,
  projectHandlers,
  resetPageState,
  spec,
  v1,
  v2,
  v3,
} from '../project-detail/testing';

beforeEach(resetPageState);

const path = `/projects/p-1/versions/new?from=${v3.id}`;

async function openForm(
  handlers: Parameters<typeof renderApp>[1] = [],
  at = path,
) {
  const view = renderApp(at, [...handlers, ...projectHandlers()]);
  await screen.findByRole(
    'heading',
    { level: 1, name: 'New version of Project_1' },
    { timeout: 5000 },
  );
  return view;
}

function created(body: { current?: unknown }, answer: object, status = 201) {
  return http.post(api('/projects/p-1/versions'), async ({ request }) => {
    body.current = await request.json();
    return HttpResponse.json(answer, { status });
  });
}

const description = () => screen.getByRole('textbox', { name: 'Description' });
const newVersion = {
  id: 'b'.repeat(64),
  description: 'Copy',
  project_id: 'p-1',
};

describe('the new-version page', () => {
  it('starts from the version, with its platforms and packages', async () => {
    await openForm();
    expect(screen.getByText(/Starts from/)).toHaveTextContent(
      'Starts from “Added scipy for the new solver” (7f3d2b1). That version stays as it is, and the new one goes on top of the newest.',
    );
    // The machine's platform comes from GET /capabilities.
    expect(
      await screen.findByRole('button', {
        name: 'Remove linux-64 · this machine',
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Remove linux-aarch64 · Linux ARM' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('textbox', { name: 'Version for numpy' }),
    ).toHaveValue('2.0');
    expect(
      screen.getByRole('combobox', { name: 'Version operator for numpy' }),
    ).toHaveTextContent('>=');
    expect(
      screen.getByRole('textbox', { name: 'Version for ipykernel' }),
    ).toHaveValue('');
    const crumbs = screen.getByRole('navigation', { name: 'breadcrumb' });
    expect(
      within(crumbs).getByRole('link', { name: 'Project_1' }),
    ).toHaveAttribute('href', `/projects/p-1/versions/${v3.id}`);
  });

  it('starts from the latest version when the URL names none', async () => {
    await openForm([], '/projects/p-1/versions/new');
    expect(screen.getByText(/Starts from/)).toHaveTextContent('(7f3d2b1)');
  });

  it('needs a description', async () => {
    const body: { current?: unknown } = {};
    const { user } = await openForm([created(body, { version: newVersion })]);
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    expect(screen.getByText('Enter a description.')).toBeInTheDocument();
    expect(description()).toHaveFocus();
    expect(body.current).toBeUndefined();
  });

  it('creates an unchanged copy, then opens it', async () => {
    const body: { current?: unknown } = {};
    const { user, router } = await openForm([
      created(body, { version: newVersion }),
    ]);
    await user.type(description(), 'Copy');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    await waitFor(() =>
      expect(body.current).toEqual({
        from_version_id: v3.id,
        description: 'Copy',
      }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(
        `/projects/p-1/versions/${newVersion.id}`,
      ),
    );
    expect(
      (await screen.findAllByText('Version created'))[0],
    ).toBeInTheDocument();
  });

  it('says in words why the install of a recorded copy could not start', async () => {
    const body: { current?: unknown } = {};
    const { user, router } = await openForm([
      created(body, {
        version: newVersion,
        install_error: {
          code: 'project_busy',
          message:
            'version bbbbbbb is recorded, but its install could not be started: project busy',
          details: {},
        },
      }),
    ]);
    await user.type(description(), 'Copy');
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(
        `/projects/p-1/versions/${newVersion.id}`,
      ),
    );
    expect(
      (await screen.findAllByText('Version couldn’t install'))[0],
    ).toBeInTheDocument();
    expect(
      screen.getAllByText(
        'This project has a job running. Wait for it, or cancel it.',
      )[0],
    ).toBeInTheDocument();
    expect(screen.queryByText(/could not be started/)).not.toBeInTheDocument();
  });

  it('shows latest in Tags, as the create form does, and never sends it', async () => {
    const body: { current?: unknown } = {};
    const { user } = await openForm([created(body, { version: newVersion })]);
    const tags = screen.getByRole('combobox', { name: 'Tags (optional)' });
    expect(tags.closest('[data-slot="combobox-chips"]')).toHaveTextContent(
      'latest',
    );
    expect(
      screen.queryByRole('button', { name: 'Remove latest' }),
    ).not.toBeInTheDocument();
    await user.type(description(), 'Copy');
    await user.type(tags, 'stable{Enter}');
    expect(
      screen.getByRole('button', { name: 'Remove stable' }),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    await waitFor(() =>
      expect(body.current).toEqual({
        from_version_id: v3.id,
        description: 'Copy',
        tags: ['stable'],
      }),
    );
  });

  it('sends the changed packages, suggests the description, and installs', async () => {
    const body: { current?: unknown } = {};
    const { user, router } = await openForm([
      created(
        body,
        {
          job: {
            id: 'job-1',
            type: 'create_version',
            status: 'running',
            project_id: 'p-1',
          },
        },
        202,
      ),
      http.get(api('/jobs/job-1'), () =>
        HttpResponse.json({
          id: 'job-1',
          type: 'create_version',
          status: 'running',
        }),
      ),
    ]);
    await user.click(screen.getByRole('button', { name: 'Remove numpy' }));
    expect(description()).toHaveValue('Removed numpy');
    expect(
      screen.getByText('Suggested from your changes.'),
    ).toBeInTheDocument();
    await user.type(
      screen.getByRole('textbox', { name: 'Package name' }),
      'SciPy',
    );
    await user.type(
      screen.getByRole('textbox', { name: 'Version' }),
      '1.11{Enter}',
    );
    expect(description()).toHaveValue('Added scipy, removed numpy');
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    await waitFor(() =>
      expect(body.current).toEqual({
        from_version_id: v3.id,
        description: 'Added scipy, removed numpy',
        install: true,
        spec: {
          platforms: ['linux-64', 'linux-aarch64'],
          channels: ['conda-forge', 'defaults'],
          packages: [
            { name: 'python', operator: '', constraint: '3.12.*' },
            { name: 'ipykernel', operator: '', constraint: '' },
            { name: 'scipy', operator: '>=', constraint: '1.11' },
          ],
        },
      }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-1'),
    );
  });

  it('leaves for the project when the version is recorded before the answer, starting from the latest', async () => {
    // A fast job: the new version is the latest by the time the create's
    // answer arrives. The form keeps the version it started from, so it
    // still leaves.
    const recorded = {
      ...v3,
      id: 'c'.repeat(64),
      description: 'Removed numpy',
      installed: false,
      tags: [],
    };
    let made = false;
    const { user, router } = await openForm(
      [
        http.post(api('/projects/p-1/versions'), () => {
          made = true;
          return HttpResponse.json(
            {
              job: {
                id: 'job-9',
                type: 'create_version',
                status: 'running',
                project_id: 'p-1',
              },
            },
            { status: 202 },
          );
        }),
        http.get(api('/jobs/job-9'), () =>
          HttpResponse.json({
            id: 'job-9',
            type: 'create_version',
            project_id: 'p-1',
            status: 'completed',
            stage: 'lock',
            version_id: recorded.id,
          }),
        ),
        http.get(api('/projects/p-1'), () =>
          HttpResponse.json({
            ...project,
            latest_version_id: made ? recorded.id : v3.id,
          }),
        ),
        http.get(api('/projects/p-1/versions'), () =>
          HttpResponse.json({
            versions: made ? [recorded, v3, v2, v1] : [v3, v2, v1],
          }),
        ),
        // The refetch of the started-from version's pixi.toml is slow: the
        // list and the project have changed well before the answer.
        http.get(api(`/projects/p-1/versions/${v3.id}/pixi.toml`), async () => {
          if (made) await delay(400);
          // Falls through to the page's handler.
          return undefined;
        }),
      ],
      '/projects/p-1/versions/new',
    );
    await user.click(screen.getByRole('button', { name: 'Remove numpy' }));
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    await waitFor(
      () =>
        expect(router.state.location.pathname).not.toBe(
          '/projects/p-1/versions/new',
        ),
      { timeout: 5000 },
    );
    expect(router.state.location.pathname).toMatch(/^\/projects\/p-1/);
  });

  it('selects the new version once its job completes, with Push to server in the toast (c17)', async () => {
    const recorded = {
      ...v3,
      id: 'c'.repeat(64),
      description: 'Removed numpy',
      installed: false,
      tags: [],
      sync_state: 'ready_to_push' as const,
    };
    let checks = 0;
    let jobDone = false;
    const { user, router } = await openForm([
      http.get(api('/server'), () =>
        HttpResponse.json({
          connection: { url: 'https://nebi.example.com' },
          linked_projects: 1,
        }),
      ),
      http.get(api('/projects/p-1/sync'), () =>
        HttpResponse.json({ link: { id: 'l-1' }, state: 'ahead', tags: [] }),
      ),
      http.post(api('/projects/p-1/sync/refresh'), () =>
        HttpResponse.json({ link: { id: 'l-1' }, state: 'ahead', tags: [] }),
      ),
      created(
        {},
        {
          job: {
            id: 'job-2',
            type: 'create_version',
            status: 'running',
            project_id: 'p-1',
          },
        },
        202,
      ),
      http.get(api('/jobs/job-2'), () => {
        const answer = jobDone
          ? { status: 'completed', stage: 'lock', version_id: recorded.id }
          : { status: 'running', stage: 'lock' };
        jobDone = true;
        return HttpResponse.json({
          id: 'job-2',
          type: 'create_version',
          project_id: 'p-1',
          project_name: 'Project_1',
          ...answer,
        });
      }),
      http.post(api('/projects/p-1/push/check'), () => {
        checks += 1;
        return refusal(503, 'server_unreachable');
      }),
      ...projectHandlers({
        project: {
          server_links: [{ id: 'l-1', active: true, status: 'ok' }],
          sync_state: 'ahead',
        },
        versions: [
          recorded,
          { ...v3, sync_state: 'on_server' },
          { ...v2, sync_state: 'on_server' },
          { ...v1, sync_state: 'on_server' },
        ],
      }),
    ]);
    await user.click(screen.getByRole('button', { name: 'Remove numpy' }));
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    await waitFor(
      () =>
        expect(router.state.location.pathname).toBe(
          `/projects/p-1/versions/${recorded.id}`,
        ),
      { timeout: 5000 },
    );
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    const toast = (
      await within(notifications).findByText('Version created')
    ).closest('[data-slot="toast"]') as HTMLElement;
    expect(toast).toHaveTextContent(
      '“Removed numpy” (ccccccc), from “Added scipy for the new solver” (7f3d2b1)',
    );
    expect(
      within(toast).queryByRole('button', { name: 'View job', hidden: true }),
    ).toBeNull();
    await user.click(
      within(toast).getByRole('button', {
        name: 'Push to server',
        hidden: true,
      }),
    );
    // The page runs it as its toolbar's Push to server does: check first.
    await waitFor(() => expect(checks).toBe(1));
  });

  it('checks a new package’s name', async () => {
    const { user } = await openForm();
    await user.click(screen.getByRole('button', { name: 'Add package' }));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Enter a package name.',
    );
    await user.type(
      screen.getByRole('textbox', { name: 'Package name' }),
      'bad name!',
    );
    await user.click(screen.getByRole('button', { name: 'Add package' }));
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Package names use letters, numbers, hyphens, underscores or dots.',
    );
  });

  it('needs a platform', async () => {
    const { user } = await openForm();
    await user.click(
      await screen.findByRole('button', {
        name: 'Remove linux-64 · this machine',
      }),
    );
    await user.click(
      screen.getByRole('button', { name: 'Remove linux-aarch64 · Linux ARM' }),
    );
    await user.type(description(), 'No platform');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    expect(screen.getByText('Add at least one platform.')).toBeInTheDocument();
  });

  it('edits pixi.toml in the editor and sends it as the manifest', async () => {
    const body: { current?: { manifest?: string } } = {};
    const { user } = await openForm([created(body, { version: newVersion })]);
    await user.click(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    );
    expect(
      screen.getByText(
        'You may lose some data that isn’t supported in the GUI editor.',
      ),
    ).toBeInTheDocument();
    const editor = screen.getByRole('textbox', { name: 'pixi.toml' });
    // [[ types a [ (user-event reads [ as the start of a key name).
    await user.type(editor, '\n[[tasks]\nstart = "x"');
    await user.type(description(), 'Tasks');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    await waitFor(() =>
      expect(body.current?.manifest).toContain('[tasks]\nstart = "x"'),
    );
    expect(body.current).not.toHaveProperty('spec');
  });

  it('checks the pixi.toml has a workspace and platforms', async () => {
    const { user } = await openForm();
    await user.click(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    );
    const editor = screen.getByRole('textbox', { name: 'pixi.toml' });
    await user.clear(editor);
    await user.type(editor, '[[dependencies]');
    await user.type(description(), 'x');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    expect(
      screen.getByText('pixi.toml needs a [workspace] table.'),
    ).toBeInTheDocument();
  });

  it('takes an operator before its version, and asks for the version', async () => {
    const body: { current?: unknown } = {};
    const { user } = await openForm([created(body, { version: newVersion })]);
    const operator = () =>
      screen.getByRole('combobox', { name: 'Version operator for ipykernel' });
    const version = () =>
      screen.getByRole('textbox', { name: 'Version for ipykernel' });
    await user.click(operator());
    await user.click(await screen.findByRole('option', { name: /at least/ }));
    expect(operator()).toHaveTextContent('>=');
    expect(version()).toHaveValue('');
    await user.type(description(), 'Pinned ipykernel');
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    const error =
      'Enter a version for ipykernel, or set its operator to None to allow any version.';
    expect(await screen.findByText(error)).toBeInTheDocument();
    expect(version()).toBeInvalid();
    expect(version()).toHaveFocus();
    expect(body.current).toBeUndefined();
    await user.type(version(), '6.29');
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    await waitFor(() =>
      expect(body.current).toMatchObject({
        install: true,
        spec: {
          packages: [
            { name: 'python', operator: '', constraint: '3.12.*' },
            { name: 'numpy', operator: '>=', constraint: '2.0' },
            { name: 'ipykernel', operator: '>=', constraint: '6.29' },
          ],
        },
      }),
    );
  });

  it('opens in the editor when the form can’t show a package', async () => {
    await openForm([
      http.get(api('/projects/p-1/versions/:version/spec'), () =>
        HttpResponse.json({
          ...spec,
          dependencies: [
            ...spec.dependencies,
            { name: 'torch', kind: 'conda', version: '*', channel: 'pytorch' },
          ],
        }),
      ),
    ]);
    expect(
      screen.getByRole('textbox', { name: 'pixi.toml' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'The form can’t show torch, so this version opens in the pixi.toml editor.',
      ),
    ).toBeInTheDocument();
  });

  it('asks before leaving with changes', async () => {
    const { user, router } = await openForm();
    await user.type(description(), 'Half done');
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Discard new version?',
    });
    expect(dialog).toHaveTextContent(
      'Your changes are discarded. “Added scipy for the new solver” (7f3d2b1) stays as it is.',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Discard' }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(
        `/projects/p-1/versions/${v3.id}`,
      ),
    );
  });

  it('leaves without asking when nothing changed', async () => {
    const { user, router } = await openForm();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(
        `/projects/p-1/versions/${v3.id}`,
      ),
    );
  });

  it('confirms a change from an older version', async () => {
    const bodies: { allow_older_base?: boolean }[] = [];
    const { user } = await openForm(
      [
        http.post(api('/projects/p-1/versions'), async ({ request }) => {
          const b = (await request.json()) as { allow_older_base?: boolean };
          bodies.push(b);
          return b.allow_older_base
            ? HttpResponse.json({ version: newVersion }, { status: 201 })
            : refusal(409, 'older_base');
        }),
      ],
      `/projects/p-1/versions/new?from=${v2.id}`,
    );
    await user.click(screen.getByRole('button', { name: 'Remove numpy' }));
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    const dialog = await screen.findByRole('dialog', {
      name: 'Start from an older version?',
    });
    expect(dialog).toHaveTextContent(
      '“Bumped Python to 3.12” (e1b2049) isn’t the newest version.',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Create anyway' }),
    );
    await waitFor(() => expect(bodies[1]?.allow_older_base).toBe(true));
  });

  it.each([
    ['invalid_request', { field: 'description' }, 'Description is blank'],
    ['tag_exists', {}, 'That tag already holds something else.'],
    [
      'invalid_tag',
      {},
      'Tags use letters, numbers, hyphens, underscores or dots.',
    ],
    ['no_platform', {}, 'Choose at least one platform.'],
  ])('shows the refusal %s at its field', async (code, details, text) => {
    const { user } = await openForm([
      http.post(api('/projects/p-1/versions'), () =>
        refusal(400, code, 'Description is blank', details),
      ),
    ]);
    await user.type(description(), 'x');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
    expect(
      screen.queryByText('Couldn’t create the version'),
    ).not.toBeInTheDocument();
  });

  it('shows invalid_manifest under the editor', async () => {
    const { user } = await openForm([
      http.post(api('/projects/p-1/versions'), () =>
        refusal(400, 'invalid_manifest'),
      ),
    ]);
    await user.click(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    );
    await user.type(
      screen.getByRole('textbox', { name: 'pixi.toml' }),
      '\n# x',
    );
    await user.type(description(), 'x');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    expect(
      await screen.findByText('The pixi.toml isn’t valid.'),
    ).toBeInTheDocument();
  });

  it.each([
    [
      'working_copy_modified',
      'The project folder has changes that aren’t in a version.',
    ],
    ['working_copy_missing', 'The project folder is missing.'],
    ['project_retired', 'This project is being deleted.'],
    [
      'version_server_only',
      'That version is only on the server. Get it first.',
    ],
    ['not_found', ''],
    ['runner_closed', ''],
  ])('shows the refusal %s in a banner', async (code, text) => {
    const { user } = await openForm([
      http.post(api('/projects/p-1/versions'), () =>
        refusal(409, code, `raw ${code}`),
      ),
    ]);
    await user.type(description(), 'x');
    await user.click(screen.getByRole('button', { name: 'Create version' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t create the version');
    if (text) expect(alert).toHaveTextContent(text);
  });

  it('shows the source that failed to load with Try again', async () => {
    renderApp(path, [
      http.get(api('/projects/p-1/versions/:version/spec'), () =>
        refusal(409, 'invalid_manifest'),
      ),
      ...projectHandlers(),
    ]);
    const alert = await screen.findByRole('alert', {}, { timeout: 5000 });
    expect(alert).toHaveTextContent('Couldn’t load the version to start from');
    expect(
      within(alert).getByRole('button', { name: 'Try again' }),
    ).toBeInTheDocument();
  });

  it('says when the version to start from is not there', async () => {
    renderApp('/projects/p-1/versions/new?from=nothing', projectHandlers());
    const alert = await screen.findByRole('alert', {}, { timeout: 5000 });
    expect(alert).toHaveTextContent('Version not found');
  });
});
