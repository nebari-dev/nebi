import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { api, refusal, renderApp } from '@/test/render';
import {
  packages,
  projectHandlers,
  resetPageState,
  spec,
  v1,
  v2,
  v3,
} from './testing';

beforeEach(resetPageState);

async function open(
  handlers: Parameters<typeof renderApp>[1] = [],
  path = '/projects/p-1',
) {
  const view = renderApp(path, [...handlers, ...projectHandlers()]);
  const details = await screen.findByRole(
    'region',
    { name: /Added scipy/ },
    { timeout: 5000 },
  );
  return { ...view, details };
}

describe('edit tags', () => {
  it('lists the version’s tags pressed and the others with where they are', async () => {
    const { user, details } = await open();
    await user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    expect(
      within(popup).getByRole('textbox', { name: 'Find or add a tag' }),
    ).toHaveFocus();
    const options = within(popup).getAllByRole('button');
    // latest is the API's: it is not offered.
    expect(options.map((o) => o.textContent)).toEqual([
      'gpuon“Initial project creation” (c73e19a)',
      'oldon“Initial project creation” (c73e19a)',
      'prodon“Initial project creation” (c73e19a)',
      'stableon“Bumped Python to 3.12” (e1b2049)',
    ]);
  });

  it('moves another version’s tag here', async () => {
    let body: unknown;
    let url = '';
    const { user, details } = await open([
      http.put(api('/projects/p-1/tags/:tag'), async ({ request }) => {
        url = request.url;
        body = await request.json();
        return HttpResponse.json({ name: 'stable', version_id: v3.id });
      }),
    ]);
    await user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    await user.click(within(popup).getByRole('button', { name: /^stable/ }));
    await waitFor(() =>
      expect(body).toEqual({ version_id: v3.id, move: true }),
    );
    expect(url).toContain('/tags/stable');
  });

  it('adds a new tag with Enter, and deletes a pressed one', async () => {
    const calls: string[] = [];
    let tags = ['latest'];
    const { user, details } = await open([
      http.put(api('/projects/p-1/tags/:tag'), ({ params }) => {
        calls.push(`PUT ${params.tag}`);
        tags = [...tags, String(params.tag)];
        return HttpResponse.json({});
      }),
      http.delete(api('/projects/p-1/tags/:tag'), ({ params, request }) => {
        calls.push(
          `DELETE ${params.tag} ${new URL(request.url).searchParams.get('version_id')}`,
        );
        tags = tags.filter((t) => t !== params.tag);
        return new HttpResponse(null, { status: 204 });
      }),
      http.get(api('/projects/p-1/versions'), () =>
        HttpResponse.json({ versions: [{ ...v3, tags }, v2, v1] }),
      ),
    ]);
    await user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    const input = within(popup).getByRole('textbox', {
      name: 'Find or add a tag',
    });
    await user.type(input, 'v2');
    expect(
      within(popup).getByRole('button', { name: 'Add tag “v2”' }),
    ).toBeInTheDocument();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(calls).toEqual(['PUT v2']));
    const pressed = await within(popup).findByRole('button', {
      name: 'v2',
      pressed: true,
    });
    await user.click(pressed);
    await waitFor(() =>
      expect(calls).toEqual(['PUT v2', `DELETE v2 ${v3.id}`]),
    );
  });

  it('takes no option with Enter or the arrows while nothing is typed', async () => {
    const calls: string[] = [];
    const { user, details } = await open([
      http.put(api('/projects/p-1/tags/:tag'), ({ params }) => {
        calls.push(`PUT ${params.tag}`);
        return HttpResponse.json({});
      }),
      http.delete(api('/projects/p-1/tags/:tag'), ({ params }) => {
        calls.push(`DELETE ${params.tag}`);
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    await user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    await user.keyboard('{Enter}');
    await user.keyboard('{ArrowDown}{Enter}');
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(calls).toEqual([]);
    expect(
      within(popup)
        .getAllByRole('button')
        .filter((b) => b.dataset.active !== undefined),
    ).toEqual([]);
  });

  it('says latest is not a tag to set', async () => {
    const { user, details } = await open();
    await user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    await user.type(within(popup).getByRole('textbox'), 'latest');
    expect(within(popup).getByRole('alert')).toHaveTextContent(
      'latest always marks the newest version.',
    );
  });

  it.each([
    ['tag_exists', 'That tag already holds something else.'],
    ['invalid_tag', 'Tags use letters, numbers, hyphens, underscores or dots.'],
    [
      'version_server_only',
      'That version is only on the server. Get it first.',
    ],
    ['not_found', ''],
  ])('shows the refusal %s in the popover', async (code, text) => {
    const { user, details } = await open([
      http.put(api('/projects/p-1/tags/:tag'), () =>
        refusal(409, code, `raw ${code}`),
      ),
    ]);
    await user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    await user.type(within(popup).getByRole('textbox'), 'new-tag{Enter}');
    const alert = await within(popup).findByRole('alert');
    if (text) expect(alert).toHaveTextContent(text);
    else expect(alert).not.toBeEmptyDOMElement();
  });

  it.each([
    ['not_found', ''],
    ['invalid_tag', 'Tags use letters, numbers, hyphens, underscores or dots.'],
  ])('shows the delete refusal %s in the popover', async (code, text) => {
    const view = renderApp(`/projects/p-1/versions/${v1.id}`, [
      http.delete(api('/projects/p-1/tags/:tag'), () =>
        refusal(409, code, `raw ${code}`),
      ),
      ...projectHandlers(),
    ]);
    const details = await screen.findByRole(
      'region',
      { name: /Initial project creation/ },
      { timeout: 5000 },
    );
    await view.user.click(
      within(details).getByRole('button', { name: 'Edit tags' }),
    );
    const popup = await screen.findByRole('dialog', { name: 'Edit tags' });
    await view.user.click(
      within(popup).getByRole('button', { name: 'prod', pressed: true }),
    );
    const alert = await within(popup).findByRole('alert');
    if (text) expect(alert).toHaveTextContent(text);
    else expect(alert).not.toBeEmptyDOMElement();
  });
});

describe('environment specification', () => {
  it('shows the channels, the platforms and the specified packages with their resolved versions', async () => {
    const { details } = await open();
    expect(
      await within(details).findByText('conda-forge, defaults'),
    ).toBeInTheDocument();
    expect(
      within(details).getByText('linux-64, linux-aarch64'),
    ).toBeInTheDocument();
    expect(
      within(details).getByRole('tab', { name: 'Specified (3)' }),
    ).toHaveAttribute('aria-selected', 'true');
    const table = await within(details).findByRole('table');
    await waitFor(() =>
      expect(
        within(table).getByRole('row', { name: 'python 3.12.* 3.12.7' }),
      ).toBeInTheDocument(),
    );
    expect(
      within(table).getByRole('row', { name: 'ipykernel * 6.29.5' }),
    ).toBeInTheDocument();
  });

  it('shows All Resolved with known, zero and unknown sizes, and the total as a lower bound', async () => {
    const { user, details } = await open();
    await user.click(
      await within(details).findByRole('tab', { name: 'All Resolved (3)' }),
    );
    const panel = within(details).getByRole('tabpanel');
    expect(
      within(panel).getByRole('row', {
        name: /python 3.12.7 conda-forge 31\u00a0MB/,
      }),
    ).toBeInTheDocument();
    // 0 is a known size; null is not.
    expect(
      within(panel).getByRole('row', {
        name: /numpy 2.1.3 conda-forge 0\u00a0B/,
      }),
    ).toBeInTheDocument();
    expect(
      within(panel).getByRole('row', {
        name: /ipykernel 6.29.5 conda-forge Unknown/,
      }),
    ).toBeInTheDocument();
    expect(panel).toHaveTextContent(
      'Download size: at least 31 MB. 1 of 3 packages have no recorded size.',
    );
    expect(
      within(details).getByRole('combobox', { name: 'Platform' }),
    ).toHaveTextContent('linux-64');
  });

  it('opens All Resolved on this machine’s platform, named so', async () => {
    const asked: (string | null)[] = [];
    const { user, details } = await open([
      http.get(api('/capabilities'), () =>
        HttpResponse.json({
          folder_picker: false,
          save_file: false,
          allowed_origins: [],
          platform: 'osx-arm64',
        }),
      ),
      http.get(api('/projects/p-1/versions/:version/spec'), () =>
        HttpResponse.json({ ...spec, platforms: ['linux-64', 'osx-arm64'] }),
      ),
      http.get(
        api('/projects/p-1/versions/:version/packages'),
        ({ request }) => {
          asked.push(new URL(request.url).searchParams.get('platform'));
          return HttpResponse.json(packages);
        },
      ),
    ]);
    await user.click(
      await within(details).findByRole('tab', { name: /All Resolved/ }),
    );
    const picker = within(details).getByRole('combobox', { name: 'Platform' });
    expect(picker).toHaveTextContent('osx-arm64 · this machine');
    expect(asked).toContain('osx-arm64');
    expect(asked).not.toContain('linux-64');
    await user.click(picker);
    expect(
      await screen.findByRole('option', { name: 'linux-64' }),
    ).toBeInTheDocument();
  });

  it.each([
    [
      {
        download_size: 31_200_000,
        unknown_sizes: 0,
        download_size_is_lower_bound: false,
      },
      'Download size: 31 MB.',
    ],
    [
      {
        download_size: null,
        unknown_sizes: 3,
        download_size_is_lower_bound: false,
      },
      'Download size: not recorded in pixi.lock.',
    ],
  ])('writes the total %o as %s', async (total, text) => {
    const { user, details } = await open([
      http.get(api('/projects/p-1/versions/:version/packages'), () =>
        HttpResponse.json({
          ...packages,
          packages: [{ ...packages.packages[0], ...total }],
        }),
      ),
    ]);
    await user.click(
      await within(details).findByRole('tab', { name: /All Resolved/ }),
    );
    expect(within(details).getByRole('tabpanel')).toHaveTextContent(text);
  });

  it('searches the packages', async () => {
    const { user, details } = await open();
    await within(details).findByRole('row', { name: /python 3.12/ });
    await user.type(
      within(details).getByRole('searchbox', { name: 'Search packages' }),
      'zzz',
    );
    expect(
      within(details).getByText('No packages match “zzz”.'),
    ).toBeInTheDocument();
  });

  it.each([
    ['invalid_lock', 'This version’s pixi.lock can’t be read.'],
    ['unsupported_lock_version', ''],
    ['files_not_fetched', ''],
    ['ambiguous_version', ''],
    ['not_found', ''],
    ['invalid_request', ''],
  ])('shows the packages refusal %s with Try again', async (code, text) => {
    const { user, details } = await open([
      http.get(api('/projects/p-1/versions/:version/packages'), () =>
        refusal(409, code),
      ),
    ]);
    await user.click(
      await within(details).findByRole('tab', { name: /All Resolved/ }),
    );
    const alert = await within(details).findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t load the resolved packages');
    if (text) expect(alert).toHaveTextContent(text);
    expect(
      within(alert).getByRole('button', { name: 'Try again' }),
    ).toBeInTheDocument();
  });

  it.each(['invalid_manifest', 'files_not_fetched', 'not_found'])(
    'shows the spec refusal %s with Try again',
    async (code) => {
      renderApp('/projects/p-1', [
        http.get(api('/projects/p-1/versions/:version/spec'), () =>
          refusal(409, code),
        ),
        ...projectHandlers(),
      ]);
      const details = await screen.findByRole(
        'region',
        { name: /Added scipy/ },
        { timeout: 5000 },
      );
      const alert = await within(details).findByRole('alert');
      expect(alert).toHaveTextContent('Couldn’t load the specification');
    },
  );
});

describe('files', () => {
  it('views pixi.toml and pixi.lock, with the path of the installed version', async () => {
    const { user, details } = await open();
    await user.click(within(details).getByRole('button', { name: 'Files' }));
    await user.click(
      await screen.findByRole('menuitem', { name: 'View pixi.toml' }),
    );
    const dialog = await screen.findByRole('dialog', { name: 'pixi.toml' });
    expect(dialog).toHaveTextContent('/home/user/Project_1/pixi.toml');
    expect(
      await within(dialog).findByText(/python = "3.12.\*"/),
    ).toBeInTheDocument();
    await user.keyboard('{Escape}');
    await user.click(within(details).getByRole('button', { name: 'Files' }));
    await user.click(
      await screen.findByRole('menuitem', { name: 'View pixi.lock' }),
    );
    const lock = await screen.findByRole('dialog', { name: 'pixi.lock' });
    expect(await within(lock).findByText('version: 6')).toBeInTheDocument();
  });

  it('downloads the archive with a link in a browser', async () => {
    const { user, details } = await open();
    await user.click(within(details).getByRole('button', { name: 'Files' }));
    const item = await screen.findByRole('menuitem', {
      name: 'Download pixi.toml and pixi.lock (.zip)',
    });
    expect(item).toHaveAttribute(
      'href',
      expect.stringContaining(`/projects/p-1/versions/${v3.id}/archive`),
    );
    expect(item).toHaveAttribute('download');
  });

  it('saves the archive with the desktop window’s dialog', async () => {
    let body: unknown;
    const { user, details } = await open([
      http.get(api('/capabilities'), () =>
        HttpResponse.json({ folder_picker: true, save_file: true }),
      ),
      http.post(api('/desktop/save-file'), async ({ request }) => {
        body = await request.json();
        return HttpResponse.json({
          path: '/home/user/Downloads/Project_1.zip',
          size_bytes: 10,
        });
      }),
    ]);
    await user.click(within(details).getByRole('button', { name: 'Files' }));
    await user.click(
      await screen.findByRole('menuitem', {
        name: 'Download pixi.toml and pixi.lock (.zip)',
      }),
    );
    await waitFor(() =>
      expect(body).toEqual({
        kind: 'version_archive',
        project_id: 'p-1',
        version: v3.id,
      }),
    );
    expect(
      (await screen.findAllByText('Archive saved'))[0],
    ).toBeInTheDocument();
  });

  it.each([
    ['save_file_unavailable', 400],
    ['window_not_ready', 409],
    ['invalid_path', 400],
    ['files_not_fetched', 409],
    ['not_found', 404],
  ])('says why the archive could not be saved: %s', async (code, status) => {
    const { user, details } = await open([
      http.get(api('/capabilities'), () =>
        HttpResponse.json({ folder_picker: true, save_file: true }),
      ),
      http.post(api('/desktop/save-file'), () => refusal(status, code)),
    ]);
    await user.click(within(details).getByRole('button', { name: 'Files' }));
    await user.click(
      await screen.findByRole('menuitem', {
        name: 'Download pixi.toml and pixi.lock (.zip)',
      }),
    );
    expect(
      (await screen.findAllByText('Couldn’t save the archive'))[0],
    ).toBeInTheDocument();
  });

  it('says nothing when the save dialog was cancelled', async () => {
    let called = false;
    const { user, details } = await open([
      http.get(api('/capabilities'), () =>
        HttpResponse.json({ folder_picker: true, save_file: true }),
      ),
      http.post(api('/desktop/save-file'), () => {
        called = true;
        return new HttpResponse(null, { status: 204 });
      }),
    ]);
    await user.click(within(details).getByRole('button', { name: 'Files' }));
    await user.click(
      await screen.findByRole('menuitem', {
        name: 'Download pixi.toml and pixi.lock (.zip)',
      }),
    );
    await waitFor(() => expect(called).toBe(true));
    expect(screen.queryByText('Archive saved')).not.toBeInTheDocument();
  });
});

describe('working copy', () => {
  it('offers to save hand edits as a version, with a required description', async () => {
    let body: unknown;
    const { user } = renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/working-copy'), () =>
        HttpResponse.json({ status: 'modified' }),
      ),
      http.post(
        api('/projects/p-1/working-copy/record'),
        async ({ request }) => {
          body = await request.json();
          return HttpResponse.json(
            { version: { id: 'a'.repeat(64), description: 'Hand edit' } },
            { status: 201 },
          );
        },
      ),
      ...projectHandlers(),
    ]);
    const banner = await screen.findByRole('alert', {}, { timeout: 5000 });
    expect(banner).toHaveTextContent('Changes that aren’t in a version');
    await user.click(
      within(banner).getByRole('button', { name: 'Save as a version' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Save your changes as a version',
    });
    await user.click(
      within(dialog).getByRole('button', { name: 'Save as a version' }),
    );
    expect(
      within(dialog).getByText('Enter a description.'),
    ).toBeInTheDocument();
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Description' }),
      'Hand edit',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Save as a version' }),
    );
    await waitFor(() => expect(body).toEqual({ description: 'Hand edit' }));
  });

  it.each([
    [
      'lock_stale',
      'The pixi.lock doesn’t match the pixi.toml. Run pixi lock first.',
    ],
    ['working_copy_missing', 'The project folder is missing.'],
    [
      'project_busy',
      'This project has a job running. Wait for it, or cancel it.',
    ],
    ['tag_exists', 'That tag already holds something else.'],
    [
      'working_copy_changed',
      'The project files changed while being read. Try again.',
    ],
  ])('shows the record refusal %s', async (code, text) => {
    const { user } = renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/working-copy'), () =>
        HttpResponse.json({ status: 'modified' }),
      ),
      http.post(api('/projects/p-1/working-copy/record'), () =>
        refusal(409, code),
      ),
      ...projectHandlers(),
    ]);
    const banner = await screen.findByRole('alert', {}, { timeout: 5000 });
    await user.click(
      within(banner).getByRole('button', { name: 'Save as a version' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Save your changes as a version',
    });
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Description' }),
      'x',
    );
    await user.click(
      within(dialog).getByRole('button', { name: 'Save as a version' }),
    );
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(text);
  });

  it('says when the project folder is missing', async () => {
    renderApp('/projects/p-1', [
      http.get(api('/projects/p-1/working-copy'), () =>
        HttpResponse.json({ status: 'missing' }),
      ),
      ...projectHandlers(),
    ]);
    expect(
      await screen.findByRole('alert', {}, { timeout: 5000 }),
    ).toHaveTextContent('The project folder is missing');
  });
});
