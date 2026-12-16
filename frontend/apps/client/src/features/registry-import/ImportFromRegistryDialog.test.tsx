import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { ghcr, quay, registries } from '@/features/publish/fixtures';
import { renderPiece } from '@/features/publish/renderPiece';
import { api, refusal } from '@/test/render';
import { ImportFromRegistryButton } from './ImportFromRegistryDialog';

const bundle = {
  name: 'my-env',
  description: 'Analysis notebooks',
  platforms: ['linux-64', 'osx-arm64'],
  digest: 'sha256:abc',
};

interface Calls {
  inspect: Record<string, string | null>[];
  imported: Record<string, unknown>[];
}

function routes(
  calls: Calls,
  {
    registryList = registries,
    repositories = () =>
      HttpResponse.json({
        repositories: [
          { name: 'example-org/my-env' },
          { name: 'example-org/other' },
        ],
        truncated: false,
      }),
    inspect = () => HttpResponse.json(bundle),
    importAnswer = () =>
      HttpResponse.json(
        {
          project: { id: 'p-9', name: 'my-env' },
          job: {
            id: 'job-9',
            type: 'registry_import',
            status: 'running',
            project_id: 'p-9',
            project_name: 'my-env',
          },
        },
        { status: 202 },
      ),
    validate = () => HttpResponse.json({ name: 'my-env' }),
  }: {
    registryList?: typeof registries;
    repositories?: () => Response;
    inspect?: () => Response;
    importAnswer?: () => Response;
    validate?: () => Response;
  } = {},
) {
  return [
    http.get(api('/registries'), () =>
      HttpResponse.json({ registries: registryList, secret_store: 'keyring' }),
    ),
    http.get(api('/registries/:id/repositories'), repositories),
    http.get(api('/registries/:id/tags'), ({ request }) => {
      const repository = new URL(request.url).searchParams.get('repository');
      return HttpResponse.json({
        tags:
          repository === 'example-org/my-env'
            ? [
                { name: 'a3f9c1b', digest: 'sha256:1' },
                { name: 'stable', digest: 'sha256:2' },
              ]
            : [],
        truncated: false,
      });
    }),
    http.get(api('/registry-bundles/inspect'), ({ request }) => {
      const params = new URL(request.url).searchParams;
      calls.inspect.push({
        reference: params.get('reference'),
        registry_id: params.get('registry_id'),
      });
      return inspect();
    }),
    http.get(api('/projects/validate-name'), validate),
    http.post(api('/projects/import-from-registry'), async ({ request }) => {
      calls.imported.push((await request.json()) as Record<string, unknown>);
      return importAnswer();
    }),
    http.get(api('/jobs/job-9'), () =>
      HttpResponse.json({
        id: 'job-9',
        type: 'registry_import',
        status: 'running',
        project_id: 'p-9',
        project_name: 'my-env',
      }),
    ),
  ];
}

async function open(options: Parameters<typeof routes>[1] = {}) {
  const calls: Calls = { inspect: [], imported: [] };
  const rendered = renderPiece(
    <ImportFromRegistryButton />,
    routes(calls, options),
  );
  await rendered.user.click(
    await screen.findByRole('button', { name: 'Import from registry' }),
  );
  const dialog = await screen.findByRole('dialog', {
    name: 'Import from registry',
  });
  return { ...rendered, calls, dialog };
}

async function choose(
  user: ReturnType<typeof renderPiece>['user'],
  field: HTMLElement,
  option: string,
) {
  await user.click(field);
  await user.click(await screen.findByRole('option', { name: option }));
}

describe('import from registry', () => {
  it('browses a saved registry, reads the bundle, offers its name, and imports and installs it', async () => {
    const { dialog, user, calls } = await open();
    const registry = within(dialog).getByRole('combobox', { name: 'Registry' });
    expect(registry).toHaveTextContent('GitHub Container Registry (ghcr.io)');
    await choose(
      user,
      await within(dialog).findByRole('combobox', { name: 'Repository' }),
      'example-org/my-env',
    );
    await choose(
      user,
      await within(dialog).findByRole('combobox', { name: 'Tag' }),
      'a3f9c1b',
    );
    expect(
      await within(dialog).findByText('Analysis notebooks'),
    ).toBeInTheDocument();
    expect(within(dialog).getByText('linux-64, osx-arm64')).toBeInTheDocument();
    expect(calls.inspect.at(-1)).toEqual({
      reference: 'ghcr.io/example-org/my-env:a3f9c1b',
      registry_id: 'r-ghcr',
    });
    const name = within(dialog).getByRole('textbox', { name: 'Project name' });
    expect(name).toHaveValue('my-env');
    const install = within(dialog).getByRole('button', {
      name: 'Import and install',
    });
    await waitFor(() => expect(install).toBeEnabled());
    await user.click(install);
    await waitFor(() =>
      expect(calls.imported).toEqual([
        {
          reference: 'ghcr.io/example-org/my-env:a3f9c1b',
          registry_id: 'r-ghcr',
          name: 'my-env',
          install: true,
        },
      ]),
    );
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Import from registry' }),
      ).toBeNull(),
    );
    expect(await screen.findByText('Importing my-env…')).toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Import from registry' }),
    ).toHaveFocus();
  });

  it('imports without installing, under a name the user typed', async () => {
    const { dialog, user, calls } = await open();
    await choose(
      user,
      await within(dialog).findByRole('combobox', { name: 'Repository' }),
      'example-org/my-env',
    );
    await choose(
      user,
      await within(dialog).findByRole('combobox', { name: 'Tag' }),
      'stable',
    );
    const name = await within(dialog).findByRole('textbox', {
      name: 'Project name',
    });
    await user.clear(name);
    await user.type(name, 'notebooks');
    const importOnly = within(dialog).getByRole('button', { name: 'Import' });
    await waitFor(() => expect(importOnly).toBeEnabled());
    await user.click(importOnly);
    await waitFor(() =>
      expect(calls.imported[0]).toMatchObject({
        name: 'notebooks',
        install: false,
      }),
    );
  });

  it('types the repository and tag of a registry that cannot be browsed', async () => {
    const { dialog, user, calls } = await open({
      repositories: () => refusal(409, 'browse_unsupported'),
    });
    const repository = await within(dialog).findByRole('textbox', {
      name: 'Repository',
    });
    expect(
      within(dialog).getByText(
        'This registry can’t be browsed. Enter the full address instead.',
      ),
    ).toBeInTheDocument();
    await user.type(repository, 'example-org/my-env');
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Tag' }),
      'a3f9c1b',
    );
    await waitFor(() =>
      expect(calls.inspect.at(-1)).toEqual({
        reference: 'ghcr.io/example-org/my-env:a3f9c1b',
        registry_id: 'r-ghcr',
      }),
    );
    expect(
      await within(dialog).findByText('Analysis notebooks'),
    ).toBeInTheDocument();
  });

  it('says why a registry’s repositories could not be listed', async () => {
    const { dialog } = await open({
      repositories: () => refusal(409, 'registry_auth_failed'),
    });
    expect(
      await within(dialog).findByText(
        'The registry refused the saved credentials. Update them, then try again.',
      ),
    ).toBeInTheDocument();
  });

  it('reads a whole address from another registry, and says what is wrong with it at the field', async () => {
    const { dialog, user, calls } = await open({
      inspect: () => refusal(404, 'reference_not_found'),
    });
    await choose(
      user,
      within(dialog).getByRole('combobox', { name: 'Registry' }),
      'Another registry, by its address',
    );
    const address = within(dialog).getByRole('textbox', { name: 'Address' });
    await user.type(address, 'docker.io/team/env:v1');
    expect(
      await within(dialog).findByText(
        'Nothing was found at that address in the registry.',
      ),
    ).toBeInTheDocument();
    expect(address).toHaveAttribute('aria-invalid', 'true');
    expect(calls.inspect.at(-1)).toEqual({
      reference: 'docker.io/team/env:v1',
      registry_id: null,
    });
    expect(
      within(dialog).getByRole('button', { name: 'Import and install' }),
    ).toBeDisabled();
  });

  it.each([
    [
      'invalid_reference',
      422,
      'That isn’t a valid repository, tag or address.',
    ],
    [
      'not_nebi_bundle',
      422,
      'That isn’t a Nebi environment: it has no pixi.toml or pixi.lock.',
    ],
    [
      'registry_denied',
      409,
      'The registry didn’t allow access to that repository.',
    ],
    [
      'registry_unreachable',
      502,
      'The registry couldn’t be reached. Check the address and your network.',
    ],
    ['bundle_too_large', 422, 'That environment’s files are too large.'],
    [
      'bundle_corrupt',
      502,
      'The registry sent files that don’t match their checksums.',
    ],
    [
      'secret_key_invalid',
      409,
      'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
    ],
  ])(
    'shows the inspect refusal %s at the address',
    async (code, status, text) => {
      const { dialog, user } = await open({
        registryList: [],
        inspect: () => refusal(status, code),
      });
      await user.type(
        within(dialog).getByRole('textbox', { name: 'Address' }),
        'ghcr.io/x/y:1',
      );
      expect(await within(dialog).findByText(text)).toBeInTheDocument();
    },
  );

  it('asks which saved registry reads an address when several have its host', async () => {
    let ambiguous = true;
    const { dialog, user, calls } = await open({
      registryList: [
        ghcr,
        { ...quay, id: 'r-ghcr-2', name: 'GHCR (bot)', host: 'ghcr.io' },
      ],
      inspect: () =>
        ambiguous
          ? refusal(409, 'ambiguous_registry', 'ambiguous', {
              candidates: [
                { id: 'r-ghcr', name: 'GitHub Container Registry' },
                { id: 'r-ghcr-2', name: 'GHCR (bot)' },
              ],
            })
          : HttpResponse.json(bundle),
    });
    await choose(
      user,
      within(dialog).getByRole('combobox', { name: 'Registry' }),
      'Another registry, by its address',
    );
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Address' }),
      'ghcr.io/example-org/my-env:a3f9c1b',
    );
    const readWith = await within(dialog).findByRole('combobox', {
      name: 'Read with',
    });
    ambiguous = false;
    await choose(user, readWith, 'GHCR (bot)');
    expect(
      await within(dialog).findByText('Analysis notebooks'),
    ).toBeInTheDocument();
    expect(calls.inspect.at(-1)).toEqual({
      reference: 'ghcr.io/example-org/my-env:a3f9c1b',
      registry_id: 'r-ghcr-2',
    });
  });

  it('keeps offering the other registries when the one picked fails, until the address changes', async () => {
    const { dialog, user, calls } = await open({
      registryList: [
        ghcr,
        { ...quay, id: 'r-ghcr-2', name: 'GHCR (bot)', host: 'ghcr.io' },
      ],
      inspect: () => {
        const id = calls.inspect.at(-1)?.registry_id;
        if (id === 'r-ghcr-2') return refusal(409, 'registry_auth_failed');
        if (id === 'r-ghcr') return HttpResponse.json(bundle);
        return refusal(409, 'ambiguous_registry', 'ambiguous', {
          candidates: [
            { id: 'r-ghcr', name: 'GitHub Container Registry' },
            { id: 'r-ghcr-2', name: 'GHCR (bot)' },
          ],
        });
      },
    });
    await choose(
      user,
      within(dialog).getByRole('combobox', { name: 'Registry' }),
      'Another registry, by its address',
    );
    const address = within(dialog).getByRole('textbox', { name: 'Address' });
    await user.type(address, 'ghcr.io/example-org/my-env:a3f9c1b');
    await choose(
      user,
      await within(dialog).findByRole('combobox', { name: 'Read with' }),
      'GHCR (bot)',
    );
    await waitFor(() =>
      expect(address).toHaveAttribute('aria-invalid', 'true'),
    );
    await choose(
      user,
      within(dialog).getByRole('combobox', { name: 'Read with' }),
      'GitHub Container Registry',
    );
    expect(
      await within(dialog).findByText('Analysis notebooks'),
    ).toBeInTheDocument();
    expect(calls.inspect.at(-1)).toEqual({
      reference: 'ghcr.io/example-org/my-env:a3f9c1b',
      registry_id: 'r-ghcr',
    });
    // Another address is asked about again, with no registry picked.
    await user.clear(address);
    await user.type(address, 'docker.io/team/env:v1');
    await waitFor(() =>
      expect(calls.inspect.at(-1)).toEqual({
        reference: 'docker.io/team/env:v1',
        registry_id: null,
      }),
    );
  });

  it('shows a taken name at the field and offers no import', async () => {
    const { dialog, user } = await open({
      registryList: [],
      validate: () => refusal(409, 'name_taken'),
    });
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Address' }),
      'ghcr.io/example-org/my-env:a3f9c1b',
    );
    const name = await within(dialog).findByRole('textbox', {
      name: 'Project name',
    });
    expect(
      await within(dialog).findByText(
        'A project with that name already exists.',
      ),
    ).toBeInTheDocument();
    expect(name).toHaveAttribute('aria-invalid', 'true');
    expect(
      within(dialog).getByRole('button', { name: 'Import and install' }),
    ).toBeDisabled();
  });

  it.each([
    ['name_taken', 409, 'A project with that name already exists.', 'field'],
    [
      'invalid_name',
      422,
      'Use letters, numbers, hyphens, underscores or dots.',
      'field',
    ],
    [
      'path_taken',
      409,
      'That folder holds another project, or is inside one.',
      'banner',
    ],
    ['path_not_empty', 409, 'That folder already has a pixi.toml.', 'banner'],
    ['protected_path', 409, 'Nebi won’t use that folder.', 'banner'],
    ['invalid_path', 422, 'A project can’t be created at that path.', 'banner'],
    [
      'secret_store_unavailable',
      500,
      'Nebi couldn’t read or write its stored secrets.',
      'banner',
    ],
    [
      'invalid_reference',
      422,
      'That isn’t a valid repository, tag or address.',
      'field',
    ],
  ])('shows the import refusal %s', async (code, status, text, where) => {
    const { dialog, user } = await open({
      registryList: [],
      importAnswer: () => refusal(status, code),
    });
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Address' }),
      'ghcr.io/example-org/my-env:a3f9c1b',
    );
    const install = await within(dialog).findByRole('button', {
      name: 'Import and install',
    });
    await waitFor(() => expect(install).toBeEnabled());
    await user.click(install);
    const message = await within(dialog).findByText(text);
    if (where === 'banner') {
      expect(within(dialog).getByRole('alert')).toHaveTextContent(
        'The project wasn’t imported',
      );
    } else {
      // The error of a field, under it (FormField of @nebi/ui).
      expect(message).toHaveAttribute('data-slot', 'field-error');
      expect(within(dialog).queryByRole('alert')).toBeNull();
    }
    expect(
      screen.getByRole('dialog', { name: 'Import from registry' }),
    ).toBeInTheDocument();
  });
});
