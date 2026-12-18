import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { api, refusal, renderApp } from '@/test/render';

const project = {
  id: 'p-new',
  name: 'my-data-project',
  path: '/home/me/nebi-projects/my-data-project',
  state: 'creating',
};
const job = {
  id: 'job-create',
  type: 'create',
  status: 'running',
  project_id: 'p-new',
  project_name: 'my-data-project',
};

interface Options {
  /** What POST /projects answers; by default the project and its job. */
  create?: () => Response | Promise<Response>;
  /** What GET /projects/validate-name answers for a name. */
  validate?: (name: string) => Response;
  folderPicker?: boolean;
  pick?: () => Response;
}

/** The handlers of the create page; the bodies POST /projects got. */
function createPage({
  create,
  validate,
  folderPicker = false,
  pick,
}: Options = {}) {
  const bodies: Record<string, unknown>[] = [];
  const handlers = [
    http.get(api('/capabilities'), () =>
      HttpResponse.json({
        folder_picker: folderPicker,
        save_file: false,
        allowed_origins: [],
        platform: 'linux-64',
      }),
    ),
    http.get(api('/projects/validate-name'), ({ request }) => {
      const name = new URL(request.url).searchParams.get('name') ?? '';
      return validate ? validate(name) : HttpResponse.json({ name });
    }),
    http.get(api('/projects/default-path'), ({ request }) => {
      const name = new URL(request.url).searchParams.get('name');
      return HttpResponse.json({ path: `/home/me/nebi-projects/${name}` });
    }),
    http.post(api('/projects'), async ({ request }) => {
      const body = (await request.json()) as Record<string, unknown>;
      bodies.push(body);
      return create
        ? create()
        : HttpResponse.json(
            { project, job: { ...job, install: !!body.install } },
            { status: 202 },
          );
    }),
    http.post(api('/desktop/pick-folder'), () =>
      pick ? pick() : new HttpResponse(null, { status: 204 }),
    ),
    http.get(api('/jobs/job-create'), () => HttpResponse.json(job)),
    http.get(api('/projects/p-new'), () => HttpResponse.json(project)),
  ];
  return { bodies, handlers };
}

function open(path = '/projects/new', options: Options = {}) {
  const page = createPage(options);
  return { ...renderApp(path, page.handlers), bodies: page.bodies };
}

const nameField = () => screen.getByRole('textbox', { name: 'Project name' });
const pathField = () =>
  screen.getByRole('textbox', { name: 'Path (optional)' });
const descriptionField = () =>
  screen.getByRole('textbox', { name: 'Description' });
const editor = () => screen.getByRole('textbox', { name: 'pixi.toml' });

/** Types into a textarea, where user-event reads [ and { as keys. */
function setEditor(text: string) {
  fireEvent.change(editor(), { target: { value: text } });
}

describe('the create page', () => {
  it('shows the form with its defaults, as the prototype has it', async () => {
    open();
    expect(
      await screen.findByRole('heading', { level: 1, name: 'New project' }),
    ).toBeInTheDocument();
    const trail = screen.getByRole('navigation', { name: 'breadcrumb' });
    expect(
      within(trail).getByRole('link', { name: 'Projects' }),
    ).toHaveAttribute('href', '/projects');
    expect(
      screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent),
    ).toEqual([
      'Project',
      'Environment',
      'Packages',
      'About the first version',
    ]);
    expect(nameField()).toHaveAttribute('placeholder', 'e.g., my-data-project');
    expect(pathField()).toHaveAttribute(
      'placeholder',
      'e.g., /home/user/projects/my-data-project',
    );
    // jsdom's user agent is Linux: this machine is linux-64.
    expect(
      screen.getByRole('button', { name: 'Remove linux-64 · this machine' }),
    ).toBeInTheDocument();
    const table = screen.getByRole('table', { name: 'Packages' });
    expect(within(table).getByText('python')).toBeInTheDocument();
    expect(
      within(table).getByRole('textbox', { name: 'Version for python' }),
    ).toHaveValue('3.11');
    expect(
      within(table).getByRole('combobox', {
        name: 'Version operator for python',
      }),
    ).toHaveTextContent('>=');
    expect(descriptionField()).toHaveValue('Initial project creation');
    // latest is always on the first version: shown, and not removable.
    expect(screen.getByText('latest')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Remove latest' }),
    ).not.toBeInTheDocument();
    for (const name of ['Cancel', 'Create', 'Create and install']) {
      expect(screen.getByRole('button', { name })).toBeEnabled();
    }
    expect(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    ).toBeInTheDocument();
  });

  it('asks for a name and a description before creating anything', async () => {
    const { user, bodies } = open();
    await user.clear(
      await screen.findByRole('textbox', { name: 'Description' }),
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText('Enter a project name.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Enter a description.')).toBeInTheDocument();
    expect(nameField()).toHaveAttribute('aria-invalid', 'true');
    expect(nameField()).toHaveFocus();
    expect(bodies).toEqual([]);
  });

  it('checks the name as it is typed, with the API', async () => {
    const { user } = open('/projects/new', {
      validate: (name) =>
        name === 'taken'
          ? refusal(409, 'name_taken')
          : name === 'bad name'
            ? refusal(422, 'invalid_name')
            : HttpResponse.json({ name }),
    });
    // The form shows once this machine's platform is read.
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'taken',
    );
    expect(
      await screen.findByText('A project with that name already exists.'),
    ).toBeInTheDocument();
    await user.clear(nameField());
    await user.type(nameField(), 'bad name');
    expect(
      await screen.findByText(
        'Use letters, numbers, hyphens, underscores or dots.',
      ),
    ).toBeInTheDocument();
    await user.clear(nameField());
    await user.type(nameField(), 'fine');
    await waitFor(() =>
      expect(nameField()).not.toHaveAttribute('aria-invalid'),
    );
  });

  it('shows where the project goes when the path is left blank', async () => {
    const { user } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await waitFor(() =>
      expect(pathField()).toHaveAttribute(
        'placeholder',
        '/home/me/nebi-projects/demo',
      ),
    );
  });

  it('creates from the form, watches the job and opens the project', async () => {
    const { user, bodies, router } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'my-data-project',
    );
    await user.type(pathField(), '/home/me/work/my-data-project');
    await user.clear(descriptionField());
    await user.type(descriptionField(), 'First cut');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-new'),
    );
    expect(bodies).toEqual([
      {
        name: 'my-data-project',
        path: '/home/me/work/my-data-project',
        description: 'First cut',
        spec: {
          platforms: ['linux-64'],
          channels: ['conda-forge'],
          packages: [{ name: 'python', operator: '>=', constraint: '3.11' }],
        },
      },
    ]);
    // The create job is watched: its toast, with Cancel.
    expect(
      await screen.findByText('Creating my-data-project…'),
    ).toBeInTheDocument();
    // Leaving after the create asks nothing.
    expect(
      screen.queryByRole('dialog', { name: 'Discard new project?' }),
    ).not.toBeInTheDocument();
  });

  it('creates and installs, with the tags but not latest', async () => {
    const { user, bodies, router } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'my-data-project',
    );
    const tags = screen.getByRole('combobox', { name: 'Tags (optional)' });
    await user.type(tags, 'stable{Tab}');
    // The list stays open, as in the prototype; Escape closes it.
    await user.keyboard('{Escape}');
    expect(
      screen.getByRole('button', { name: 'Remove stable' }),
    ).toBeInTheDocument();
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects/p-new'),
    );
    expect(bodies[0]).toMatchObject({
      name: 'my-data-project',
      description: 'Initial project creation',
      tags: ['stable'],
      install: true,
    });
    expect(bodies[0]).not.toHaveProperty('path');
  });

  it('says a create that does not install leaves the install for later, as its job says', async () => {
    let status = 'running';
    const page = createPage();
    const { user } = renderApp('/projects/new', [
      http.get(api('/jobs/job-create'), () =>
        HttpResponse.json({ ...job, install: false, status }),
      ),
      ...page.handlers,
    ]);
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'my-data-project',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    await within(notifications).findByText('Creating my-data-project…');
    status = 'completed';
    const created = await within(notifications).findByText(
      'my-data-project created',
      {},
      { timeout: 5000 },
    );
    expect(created.closest('[data-slot="toast"]')).toHaveTextContent(
      'Its first version is saved on this machine. Install it when you need it.',
    );
  });

  it('says the project is created once its install starts, as the prototype does (x10)', async () => {
    let stage = 'lock';
    const page = createPage();
    const { user } = renderApp('/projects/new', [
      http.get(api('/jobs/job-create'), () =>
        HttpResponse.json({ ...job, install: true, stage }),
      ),
      ...page.handlers,
    ]);
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'my-data-project',
    );
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    const notifications = screen.getByRole('region', { name: 'Notifications' });
    expect(
      await within(notifications).findByText('Creating my-data-project…'),
    ).toBeInTheDocument();
    stage = 'install';
    const created = await within(notifications).findByText(
      'my-data-project created',
      {},
      { timeout: 5000 },
    );
    const toast = created.closest('[data-slot="toast"]') as HTMLElement;
    expect(toast).toHaveTextContent(
      'Its first version is saved. Installing it now.',
    );
    expect(toast).toHaveAttribute('data-variant', 'success');
    expect(
      within(toast).queryByRole('button', { name: 'Cancel', hidden: true }),
    ).toBeNull();
    // The project page follows the install with its strips.
    const { useProjectPageState } = await import('../project-detail/store');
    expect(useProjectPageState.getState().installs['p-new']).toEqual({
      versionId: '',
      jobId: 'job-create',
    });
  });

  it('refuses a tag the API would refuse, before sending', async () => {
    const { user, bodies } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.type(
      screen.getByRole('combobox', { name: 'Tags (optional)' }),
      'sha-1{Tab}',
    );
    await user.keyboard('{Escape}');
    expect(
      screen.getByText(
        '“sha-1” can’t be used: tags starting with sha- are kept for Nebi.',
      ),
    ).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(bodies).toEqual([]);
  });

  it('asks for a full path in a browser', async () => {
    const { user, bodies } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.type(pathField(), '~/projects/demo');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText(
        'Enter a full path, such as /home/user/projects/my-data-project.',
      ),
    ).toBeInTheDocument();
    expect(pathField()).toHaveFocus();
    expect(bodies).toEqual([]);
  });

  it('asks for a platform', async () => {
    const { user, bodies } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(
      screen.getByRole('button', { name: 'Remove linux-64 · this machine' }),
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText('Add at least one platform.'),
    ).toBeInTheDocument();
    expect(bodies).toEqual([]);
  });

  it('adds, updates and removes packages', async () => {
    const { user } = open();
    const name = await screen.findByRole('textbox', { name: 'Package name' });
    await user.click(screen.getByRole('button', { name: 'Add package' }));
    expect(
      await screen.findByText('Enter a package name.'),
    ).toBeInTheDocument();
    await user.type(name, 'num py');
    await user.click(screen.getByRole('button', { name: 'Add package' }));
    expect(
      await screen.findByText(
        'Package names use letters, numbers, hyphens, underscores or dots.',
      ),
    ).toBeInTheDocument();
    await user.clear(name);
    await user.type(name, 'numpy');
    await user.type(screen.getByPlaceholderText('e.g. 1.0'), '2.0{Enter}');
    const table = screen.getByRole('table', { name: 'Packages' });
    expect(
      within(table).getByRole('textbox', { name: 'Version for numpy' }),
    ).toHaveValue('2.0');
    // Adding it again updates it.
    await user.type(name, 'numpy');
    await user.type(screen.getByPlaceholderText('e.g. 1.0'), '2.1{Enter}');
    expect(await screen.findByText('Updated numpy')).toBeInTheDocument();
    expect(
      screen.getByText('Version constraint is now >=2.1.'),
    ).toBeInTheDocument();
    expect(
      within(table).getByRole('textbox', { name: 'Version for numpy' }),
    ).toHaveValue('2.1');
    await user.click(
      within(table).getByRole('button', { name: 'Remove numpy' }),
    );
    await user.click(
      within(table).getByRole('button', { name: 'Remove python' }),
    );
    expect(
      within(table).getByText(
        'No packages yet. You can still create an empty project.',
      ),
    ).toBeInTheDocument();
  });

  it('sends a package with no version as any version', async () => {
    const { user, bodies } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.clear(
      screen.getByRole('textbox', { name: 'Version for python' }),
    );
    await user.tab();
    await user.type(
      screen.getByRole('textbox', { name: 'Package name' }),
      'pandas{Enter}',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0].spec).toMatchObject({
      packages: [{ name: 'python' }, { name: 'pandas' }],
    });
  });

  it('takes an operator before its version, and asks for the version', async () => {
    const { user, bodies } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.type(
      screen.getByRole('textbox', { name: 'Package name' }),
      'pandas{Enter}',
    );
    const operator = () =>
      screen.getByRole('combobox', { name: 'Version operator for pandas' });
    const version = () =>
      screen.getByRole('textbox', { name: 'Version for pandas' });
    expect(operator()).toHaveTextContent('None');
    await user.click(operator());
    await user.click(await screen.findByRole('option', { name: /exactly/ }));
    // The operator stays with no version typed, and nothing is said yet.
    expect(operator()).toHaveTextContent('==');
    expect(version()).toHaveValue('');
    expect(version()).not.toBeInvalid();
    const error =
      'Enter a version for pandas, or set its operator to None to allow any version.';
    for (const button of ['Create and install', 'Create']) {
      await user.click(screen.getByRole('button', { name: button }));
      expect(await screen.findByText(error)).toBeInTheDocument();
    }
    expect(version()).toBeInvalid();
    expect(version()).toHaveFocus();
    expect(bodies).toHaveLength(0);
    await user.type(version(), '2.2');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(screen.queryByText(error)).not.toBeInTheDocument();
    expect(bodies[0].spec).toMatchObject({
      packages: [
        { name: 'python', operator: '>=', constraint: '3.11' },
        { name: 'pandas', operator: '==', constraint: '2.2' },
      ],
    });
  });
});

describe('the pixi.toml editor', () => {
  it('opens from ?mode=toml with the default pixi.toml', async () => {
    open('/projects/new?mode=toml');
    expect(
      await screen.findByRole('button', { name: 'Open in GUI editor' }),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'You may lose some data that isn’t supported in the GUI editor.',
      ),
    ).toBeInTheDocument();
    expect(editor()).toHaveValue(
      '[workspace]\nname = ""\nchannels = ["conda-forge"]\nplatforms = ["linux-64"]\n\n[dependencies]\npython = ">=3.11"\n',
    );
    expect(
      screen.queryByRole('heading', { name: 'Environment' }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole('heading', { level: 2, name: 'pixi.toml' }),
    ).toBeInTheDocument();
  });

  it('takes the form over, and the name follows the Project name', async () => {
    const { user } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.type(
      screen.getByRole('textbox', { name: 'Package name' }),
      'numpy',
    );
    await user.type(screen.getByPlaceholderText('e.g. 1.0'), '2.0{Enter}');
    await user.click(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    );
    expect(editor()).toHaveValue(
      '[workspace]\nname = "demo"\nchannels = ["conda-forge"]\nplatforms = ["linux-64"]\n\n[dependencies]\npython = ">=3.11"\nnumpy = ">=2.0"\n',
    );
    await user.type(nameField(), '-2');
    expect((editor() as HTMLTextAreaElement).value).toContain(
      'name = "demo-2"',
    );
  });

  it('reads pixi.toml back into the form and says what it left out', async () => {
    const { user } = open('/projects/new?mode=toml');
    await screen.findByRole('textbox', { name: 'pixi.toml' });
    setEditor(`[workspace]
name = "from-toml"
channels = ["conda-forge", "bioconda"]
platforms = ["linux-64", "osx-arm64"]

[dependencies]
python = "3.12.*"
numpy = { version = ">=2", channel = "bioconda" }

[tasks]
start = "python main.py"
`);
    await user.click(
      screen.getByRole('button', { name: 'Open in GUI editor' }),
    );
    expect(nameField()).toHaveValue('from-toml');
    expect(
      screen.getByRole('button', {
        name: 'Remove osx-arm64 · macOS Apple silicon',
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('textbox', { name: 'Version for python' }),
    ).toHaveValue('3.12.*');
    expect(
      screen.getByRole('textbox', { name: 'Version for numpy' }),
    ).toHaveValue('2');
    expect(
      await screen.findByText(
        'The form can’t show [dependencies] numpy, [tasks]',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        'Those tables were left out. Switch back to the pixi.toml editor to add them again.',
      ),
    ).toBeInTheDocument();
    // The channels the form does not show are kept.
    await user.click(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    );
    expect((editor() as HTMLTextAreaElement).value).toContain(
      'channels = ["conda-forge", "bioconda"]',
    );
  });

  it('creates from pixi.toml, sending it as the manifest', async () => {
    const { user, bodies } = open('/projects/new?mode=toml');
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'my-data-project',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]).toEqual({
      name: 'my-data-project',
      description: 'Initial project creation',
      manifest:
        '[workspace]\nname = "my-data-project"\nchannels = ["conda-forge"]\nplatforms = ["linux-64"]\n\n[dependencies]\npython = ">=3.11"\n',
    });
  });

  it('refuses a pixi.toml with no [workspace] or no platform', async () => {
    const { user, bodies } = open('/projects/new?mode=toml');
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    setEditor('[dependencies]\npython = "*"\n');
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText('pixi.toml needs a [workspace] table.'),
    ).toBeInTheDocument();
    expect(editor()).toHaveAttribute('aria-invalid', 'true');
    setEditor('[workspace]\nname = "demo"\nplatforms = []\n');
    expect(
      await screen.findByText('List at least one platform in platforms = [ ].'),
    ).toBeInTheDocument();
    expect(bodies).toEqual([]);
  });

  it('says a syntax error is one, not that platforms are missing', async () => {
    const { user, bodies } = open('/projects/new?mode=toml');
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    setEditor(
      '[workspace]\nname = "demo"\nchannels = ["conda-forge"]\nplatforms = [\n\n[dependencies]\npython = "*"\n',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText(
        'pixi.toml has a syntax error on line 4: a “[” or “{” is never closed.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByText('List at least one platform in platforms = [ ].'),
    ).not.toBeInTheDocument();
    expect(bodies).toEqual([]);
  });
});

describe('the refusals of POST /projects', () => {
  const cases: [string, Response, string, () => HTMLElement][] = [
    [
      'name_taken',
      refusal(409, 'name_taken'),
      'A project with that name already exists.',
      nameField,
    ],
    [
      'path_taken',
      refusal(409, 'path_taken'),
      'That folder holds another project, or is inside one.',
      pathField,
    ],
    [
      'path_not_empty',
      refusal(409, 'path_not_empty'),
      'That folder already has a pixi.toml.',
      pathField,
    ],
    [
      'protected_path',
      refusal(409, 'protected_path'),
      'Nebi won’t use that folder.',
      pathField,
    ],
    [
      'invalid_path',
      refusal(422, 'invalid_path'),
      'A project can’t be created at that path.',
      pathField,
    ],
    [
      'invalid_request (description)',
      refusal(422, 'invalid_request', 'Enter a description.', {
        field: 'description',
      }),
      'Enter a description.',
      descriptionField,
    ],
  ];
  for (const [code, answer, text, field] of cases) {
    it(`shows ${code} at its field`, async () => {
      const { user } = open('/projects/new', { create: () => answer.clone() });
      await user.type(
        await screen.findByRole('textbox', { name: 'Project name' }),
        'demo',
      );
      await user.type(pathField(), '/home/me/demo');
      await user.click(screen.getByRole('button', { name: 'Create' }));
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(field()).toHaveAttribute('aria-invalid', 'true');
    });
  }

  it('shows invalid_tag at the tags', async () => {
    const { user } = open('/projects/new', {
      create: () => refusal(422, 'invalid_tag'),
    });
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText(
        'Tags use letters, numbers, hyphens, underscores or dots.',
      ),
    ).toBeInTheDocument();
  });

  it('shows no_platform at the platforms', async () => {
    const { user } = open('/projects/new', {
      create: () => refusal(422, 'no_platform'),
    });
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText('Choose at least one platform.'),
    ).toBeInTheDocument();
  });

  it('shows invalid_manifest under the pixi.toml editor', async () => {
    const { user } = open('/projects/new?mode=toml', {
      create: () => refusal(422, 'invalid_manifest'),
    });
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    expect(
      await screen.findByText('The pixi.toml isn’t valid.'),
    ).toBeInTheDocument();
    expect(editor()).toHaveAttribute('aria-invalid', 'true');
    // Changing it takes the refusal away until the next create.
    setEditor(`${(editor() as HTMLTextAreaElement).value}\n`);
    expect(
      screen.queryByText('The pixi.toml isn’t valid.'),
    ).not.toBeInTheDocument();
  });

  it('shows invalid_manifest from the form above the buttons', async () => {
    const { user } = open('/projects/new', {
      create: () => refusal(422, 'invalid_manifest'),
    });
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('Couldn’t create the project');
    expect(banner).toHaveTextContent('The pixi.toml isn’t valid.');
  });

  it('shows any other refusal above the buttons, and stays on the page', async () => {
    const { user, router } = open('/projects/new', {
      create: () => refusal(413, 'body_too_large'),
    });
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(
      screen.getByRole('button', { name: 'Create and install' }),
    );
    const banner = await screen.findByRole('alert');
    expect(banner).toHaveTextContent('That is too large to send.');
    expect(router.state.location.pathname).toBe('/projects/new');
    expect(screen.getByRole('button', { name: 'Create' })).toBeEnabled();
  });

  it('disables both buttons while the create is sent', async () => {
    let answer: (r: Response) => void = () => {};
    const { user } = open('/projects/new', {
      create: () =>
        new Promise<Response>((resolve) => {
          answer = resolve;
        }),
    });
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'demo',
    );
    await user.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() =>
      expect(
        screen.getByRole('button', { name: 'Create and install' }),
      ).toBeDisabled(),
    );
    // The button that was pressed shows that it is working.
    expect(
      screen.getByRole('button', { name: /^Loading\s*Create$/ }),
    ).toBeDisabled();
    answer(HttpResponse.json({ project, job }, { status: 202 }));
  });
});

describe('the folder', () => {
  it('is typed in a browser: the folder button says why it does nothing', async () => {
    const { user } = open();
    const button = await screen.findByRole('button', {
      name: 'Choose a folder',
    });
    expect(button).toHaveAttribute('aria-disabled', 'true');
    await user.hover(button);
    expect(
      await screen.findByText(
        'Choosing a folder needs the desktop app. Type the path instead.',
      ),
    ).toBeInTheDocument();
  });

  it('is chosen with the native dialog in the desktop window', async () => {
    const { user } = open('/projects/new', {
      folderPicker: true,
      pick: () => HttpResponse.json({ path: '/home/me/chosen' }),
    });
    const button = await screen.findByRole('button', {
      name: 'Choose a folder',
    });
    await waitFor(() => expect(button).not.toHaveAttribute('aria-disabled'));
    await user.click(button);
    await waitFor(() => expect(pathField()).toHaveValue('/home/me/chosen'));
  });

  it('stays as it was when the dialog is cancelled', async () => {
    const { user } = open('/projects/new', { folderPicker: true });
    await user.type(
      await screen.findByRole('textbox', { name: 'Path (optional)' }),
      '/home/me/typed',
    );
    const button = screen.getByRole('button', { name: 'Choose a folder' });
    await waitFor(() => expect(button).not.toHaveAttribute('aria-disabled'));
    await user.click(button);
    await waitFor(() => expect(pathField()).toHaveValue('/home/me/typed'));
  });

  it('shows why the dialog could not open', async () => {
    const { user } = open('/projects/new', {
      folderPicker: true,
      pick: () => refusal(503, 'window_not_ready'),
    });
    const button = await screen.findByRole('button', {
      name: 'Choose a folder',
    });
    await waitFor(() => expect(button).not.toHaveAttribute('aria-disabled'));
    await user.click(button);
    expect(
      await screen.findByText(
        'The desktop window isn’t open yet. Try again in a moment.',
      ),
    ).toBeInTheDocument();
  });
});

describe('leaving with changes', () => {
  it('leaves at once with no changes', async () => {
    const { user, router } = open();
    await user.click(await screen.findByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/projects'),
    );
  });

  it('asks before Cancel, and Go back stays', async () => {
    const { user, router } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'my-data-project',
    );
    const cancel = screen.getByRole('button', { name: 'Cancel' });
    await user.click(cancel);
    const dialog = await screen.findByRole('dialog', {
      name: 'Discard new project?',
    });
    expect(dialog).toHaveTextContent('Any filled data will be discarded.');
    await user.click(within(dialog).getByRole('button', { name: 'Go back' }));
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Discard new project?' }),
      ).not.toBeInTheDocument(),
    );
    expect(router.state.location.pathname).toBe('/projects/new');
    expect(nameField()).toHaveValue('my-data-project');
  });

  it('asks before leaving by the top bar, and Discard leaves', async () => {
    const { user, router } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'x',
    );
    await user.click(
      within(screen.getByRole('banner')).getByRole('link', { name: 'Jobs' }),
    );
    const dialog = await screen.findByRole('dialog', {
      name: 'Discard new project?',
    });
    await user.click(within(dialog).getByRole('button', { name: 'Discard' }));
    await waitFor(() => expect(router.state.location.pathname).toBe('/jobs'));
  });

  it('asks after a change to the pixi.toml alone', async () => {
    const { user } = open('/projects/new?mode=toml');
    await screen.findByRole('textbox', { name: 'pixi.toml' });
    setEditor('[workspace]\nname = ""\n');
    await user.click(
      within(screen.getByRole('navigation', { name: 'breadcrumb' })).getByRole(
        'link',
        { name: 'Projects' },
      ),
    );
    expect(
      await screen.findByRole('dialog', { name: 'Discard new project?' }),
    ).toBeInTheDocument();
  });

  it('switches between the form and the editor without asking', async () => {
    const { user } = open();
    await user.type(
      await screen.findByRole('textbox', { name: 'Project name' }),
      'x',
    );
    await user.click(
      screen.getByRole('button', { name: 'Open in TOML editor' }),
    );
    expect(editor()).toBeInTheDocument();
    expect(
      screen.queryByRole('dialog', { name: 'Discard new project?' }),
    ).not.toBeInTheDocument();
  });
});
