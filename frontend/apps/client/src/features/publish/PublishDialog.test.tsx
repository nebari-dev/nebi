import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { api, refusal } from '@/test/render';
import {
  defaults,
  job,
  PROJECT_ID,
  publication,
  registries,
  VERSION_ID,
  version,
} from './fixtures';
import { PublishButton } from './PublishButton';
import type { Publication } from './plan';
import { renderPiece } from './renderPiece';

interface Setup {
  publications?: Publication[];
  registryList?: typeof registries;
  versionOver?: Record<string, unknown>;
}

function reads({
  publications = [publication()],
  registryList = registries,
  versionOver = {},
}: Setup = {}) {
  return [
    http.get(api(`/projects/${PROJECT_ID}/versions`), () =>
      HttpResponse.json({ versions: [{ ...version, ...versionOver }] }),
    ),
    http.get(api('/registries'), () =>
      HttpResponse.json({ registries: registryList, secret_store: 'keyring' }),
    ),
    http.get(
      api(`/projects/${PROJECT_ID}/versions/:ref/publish-defaults`),
      () =>
        HttpResponse.json({
          ...defaults,
          targets: defaults.targets.filter((t) =>
            registryList.some((r) => r.id === t.registry_id),
          ),
        }),
    ),
    http.get(api(`/projects/${PROJECT_ID}/publications`), () =>
      HttpResponse.json({ publications }),
    ),
  ];
}

/** A job whose GET answers with whatever status holds now. */
function jobRoute(id: string, type: string) {
  const state = { status: 'running', error_code: '', error: '' };
  return {
    state,
    handler: http.get(api(`/jobs/${id}`), () =>
      HttpResponse.json(job({ id, type, ...state })),
    ),
  };
}

async function openDialog(
  setup: Setup = {},
  more: ReturnType<typeof http.get>[] = [],
) {
  const rendered = renderPiece(
    <PublishButton projectId={PROJECT_ID} versionId={VERSION_ID} />,
    [...more, ...reads(setup)],
  );
  await rendered.user.click(
    await screen.findByRole('button', { name: 'Publish' }),
  );
  const dialog = await screen.findByRole('dialog', {
    name: 'Publish this version',
  });
  await within(dialog).findByText('GitHub Container Registry');
  return { ...rendered, dialog };
}

const switchOf = (dialog: HTMLElement, name: string) =>
  within(dialog).getByRole('switch', { name });

describe('the publish dialog', () => {
  it('shows the version, one row per registry with its reference, and the switches as published', async () => {
    const { dialog } = await openDialog();
    expect(within(dialog).getByText(version.description)).toBeInTheDocument();
    expect(within(dialog).getByText('sam.garcia · 2 Dec')).toBeInTheDocument();
    expect(within(dialog).getByText('b6a9d13')).toBeInTheDocument();
    expect(
      within(dialog).getByText('ghcr.io/example-org/project_1:stable'),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText('quay.io/nebari/project_1:b6a9d13'),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText('harbor.example.com/ml/project_1:b6a9d13'),
    ).toBeInTheDocument();
    expect(switchOf(dialog, 'GitHub Container Registry')).toBeChecked();
    expect(switchOf(dialog, 'Quay')).not.toBeChecked();
    expect(switchOf(dialog, 'Internal Harbor')).not.toBeChecked();
    expect(within(dialog).getByRole('button', { name: 'Save' })).toBeDisabled();
    expect(within(dialog).queryByRole('button', { name: /^Edit/ })).toBeNull();
  });

  it('publishes to a registry switched on, watching the job, and says so when it ends', async () => {
    let body: unknown;
    const route = jobRoute('job-1', 'publish');
    const { dialog, user } = await openDialog({}, [
      http.post(
        api(`/projects/${PROJECT_ID}/versions/:ref/publish`),
        async ({ request, params }) => {
          body = { ref: params.ref, ...((await request.json()) as object) };
          return HttpResponse.json({ job: job() }, { status: 202 });
        },
      ),
      route.handler,
    ]);
    await user.click(switchOf(dialog, 'Quay'));
    expect(
      within(dialog).getByRole('button', {
        name: 'Edit the reference in Quay',
      }),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(
        screen.queryByRole('dialog', { name: 'Publish this version' }),
      ).toBeNull(),
    );
    expect(body).toEqual({
      ref: VERSION_ID,
      targets: [
        {
          registry_id: 'r-quay',
          repository: 'nebari/project_1',
          tag: 'b6a9d13',
        },
      ],
    });
    expect(
      await screen.findByText('Publishing to quay.io…'),
    ).toBeInTheDocument();
    route.state.status = 'completed';
    expect(
      await screen.findByText('Published to quay.io', undefined, {
        timeout: 3000,
      }),
    ).toBeInTheDocument();
    expect(
      screen.getByText('“Swapped tensorflow for scikit-learn” (b6a9d13)'),
    ).toBeInTheDocument();
    // Focus is back on the button that opened the dialog.
    expect(screen.getByRole('button', { name: 'Publish' })).toHaveFocus();
  });

  it('edits the reference of a registry switched on, and refuses one that is not repository:tag', async () => {
    let body: { targets?: unknown[] } = {};
    const { dialog, user } = await openDialog({}, [
      http.post(
        api(`/projects/${PROJECT_ID}/versions/:ref/publish`),
        async ({ request }) => {
          body = (await request.json()) as typeof body;
          return HttpResponse.json({ job: job() }, { status: 202 });
        },
      ),
      jobRoute('job-1', 'publish').handler,
    ]);
    await user.click(switchOf(dialog, 'Quay'));
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Edit the reference in Quay',
      }),
    );
    const field = within(dialog).getByRole('textbox', {
      name: 'Repository and tag',
    });
    expect(field).toHaveValue('nebari/project_1:b6a9d13');
    expect(field).toHaveFocus();
    expect(within(dialog).getByText('quay.io/')).toBeInTheDocument();
    await user.clear(field);
    await user.type(field, 'Not a reference');
    expect(field).toHaveAttribute('aria-invalid', 'true');
    expect(
      within(dialog).getByText(
        'Use repository:tag, e.g. nebari/project_1:b6a9d13.',
      ),
    ).toBeInTheDocument();
    await user.clear(field);
    await user.type(field, 'nebari/project_1:stable{Enter}');
    expect(
      within(dialog).getByText('quay.io/nebari/project_1:stable'),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(body.targets).toEqual([
        {
          registry_id: 'r-quay',
          repository: 'nebari/project_1',
          tag: 'stable',
        },
      ]),
    );
  });

  it('Escape in the reference field keeps the reference and the dialog', async () => {
    const { dialog, user } = await openDialog();
    await user.click(switchOf(dialog, 'Quay'));
    await user.click(
      within(dialog).getByRole('button', {
        name: 'Edit the reference in Quay',
      }),
    );
    const field = within(dialog).getByRole('textbox', {
      name: 'Repository and tag',
    });
    await user.type(field, 'x{Escape}');
    expect(
      screen.getByRole('dialog', { name: 'Publish this version' }),
    ).toBeInTheDocument();
    expect(
      within(dialog).getByText('quay.io/nebari/project_1:b6a9d13'),
    ).toBeInTheDocument();
  });

  it('unpublishes a registry switched off, after saying what it does', async () => {
    let unpublished = '';
    const { dialog, user } = await openDialog({}, [
      http.post(api('/publications/:id/unpublish'), ({ params }) => {
        unpublished = String(params.id);
        return HttpResponse.json(
          { job: job({ id: 'job-2', type: 'unpublish' }) },
          { status: 202 },
        );
      }),
      jobRoute('job-2', 'unpublish').handler,
    ]);
    await user.click(switchOf(dialog, 'GitHub Container Registry'));
    expect(
      within(dialog).getByText(
        'Will be unpublished. Pulls of this tag will stop working.',
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(unpublished).toBe('pub-ghcr'));
    expect(
      await screen.findByText('Unpublishing from ghcr.io…'),
    ).toBeInTheDocument();
  });

  it('forgets, rather than unpublishes, in a registry that does not delete', async () => {
    let forgotten = '';
    const { dialog, user } = await openDialog(
      {
        publications: [
          publication({
            id: 'pub-harbor',
            registry_id: 'r-harbor',
            host: 'harbor.example.com',
            repository: 'ml/project_1',
            tag: 'b6a9d13',
          }),
        ],
      },
      [
        http.delete(api('/publications/:id'), ({ params }) => {
          forgotten = String(params.id);
          return new HttpResponse(null, { status: 204 });
        }),
      ],
    );
    await user.click(switchOf(dialog, 'Internal Harbor'));
    expect(
      within(dialog).getByText(
        'This registry doesn’t delete published content. Saving forgets the publication here; the tag stays in the registry.',
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(forgotten).toBe('pub-harbor'));
    expect(
      await screen.findByText('Forgotten in harbor.example.com'),
    ).toBeInTheDocument();
  });

  it('runs a publish and an unpublish one after the other, as a project runs one job at a time', async () => {
    const calls: string[] = [];
    const publishJob = jobRoute('job-1', 'publish');
    const { dialog, user } = await openDialog({}, [
      http.post(api(`/projects/${PROJECT_ID}/versions/:ref/publish`), () => {
        calls.push('publish');
        return HttpResponse.json({ job: job() }, { status: 202 });
      }),
      http.post(api('/publications/:id/unpublish'), () => {
        calls.push('unpublish');
        return HttpResponse.json(
          { job: job({ id: 'job-2', type: 'unpublish' }) },
          { status: 202 },
        );
      }),
      publishJob.handler,
      jobRoute('job-2', 'unpublish').handler,
    ]);
    await user.click(switchOf(dialog, 'Quay'));
    await user.click(switchOf(dialog, 'GitHub Container Registry'));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await screen.findByText('Publishing to quay.io…');
    expect(calls).toEqual(['publish']);
    publishJob.state.status = 'completed';
    await waitFor(() => expect(calls).toEqual(['publish', 'unpublish']), {
      timeout: 3000,
    });
    expect(
      await screen.findByText('Unpublishing from ghcr.io…'),
    ).toBeInTheDocument();
  });

  it.each([
    [
      'reference_taken',
      'Another version is already published at that address.',
    ],
    [
      'already_published',
      'This version is already published to that registry.',
    ],
    ['invalid_reference', 'That isn’t a valid repository, tag or address.'],
  ])('shows %s at the registry it is about', async (code, text) => {
    const { dialog, user } = await openDialog({}, [
      http.post(api(`/projects/${PROJECT_ID}/versions/:ref/publish`), () =>
        refusal(code === 'invalid_reference' ? 422 : 409, code, code, {
          target: 0,
        }),
      ),
    ]);
    await user.click(switchOf(dialog, 'Quay'));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const row = (await within(dialog).findByText(text)).closest('li');
    expect(row).toHaveTextContent('Quay');
    expect(
      screen.getByRole('dialog', { name: 'Publish this version' }),
    ).toBeInTheDocument();
  });

  it.each([
    [
      'project_busy',
      409,
      'This project has a job running. Wait for it, or cancel it.',
    ],
    [
      'version_server_only',
      409,
      'That version is only on the server. Get it first.',
    ],
    ['invalid_target', 422, 'Each registry and each address can be used once.'],
    [
      'not_found',
      404,
      'That doesn’t exist any more. It may have been deleted.',
    ],
    [
      'ambiguous_version',
      409,
      'More than one version matches. Use more characters of the ID.',
    ],
  ])('shows %s in the dialog', async (code, status, text) => {
    const { dialog, user } = await openDialog({}, [
      http.post(api(`/projects/${PROJECT_ID}/versions/:ref/publish`), () =>
        refusal(status, code),
      ),
    ]);
    await user.click(switchOf(dialog, 'Quay'));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const banner = await within(dialog).findByRole('alert');
    expect(banner).toHaveTextContent('Nothing was published');
    expect(banner).toHaveTextContent(text);
  });

  it.each([
    ['not_published', 'This version isn’t published there.'],
    [
      'registry_removed',
      'The registry was removed, so this can only be forgotten.',
    ],
    [
      'unpublish_unsupported',
      'This registry doesn’t delete published content. Forget it instead.',
    ],
    [
      'project_busy',
      'This project has a job running. Wait for it, or cancel it.',
    ],
  ])('shows the unpublish refusal %s at its registry', async (code, text) => {
    const { dialog, user } = await openDialog({}, [
      http.post(api('/publications/:id/unpublish'), () => refusal(409, code)),
    ]);
    await user.click(switchOf(dialog, 'GitHub Container Registry'));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    const row = (await within(dialog).findByText(text)).closest('li');
    expect(row).toHaveTextContent('GitHub Container Registry');
  });

  it('waits on a registry whose publish runs, and says why the last publish failed', async () => {
    const { dialog } = await openDialog({
      publications: [
        publication({ status: 'publishing' }),
        publication({
          id: 'pub-quay',
          registry_id: 'r-quay',
          host: 'quay.io',
          repository: 'nebari/project_1',
          tag: 'b6a9d13',
          status: 'failed',
          error_code: 'auth_failed',
        }),
      ],
    });
    expect(switchOf(dialog, 'GitHub Container Registry')).toBeChecked();
    expect(switchOf(dialog, 'GitHub Container Registry')).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(dialog).getByText('Publishing…')).toBeInTheDocument();
    expect(switchOf(dialog, 'Quay')).not.toBeChecked();
    expect(
      within(dialog).getByText(
        'The last publish failed: The registry refused the saved credentials.',
      ),
    ).toBeInTheDocument();
  });

  it('lists a publication whose registry was removed, which can only be forgotten', async () => {
    const { dialog, user } = await openDialog({
      publications: [
        publication(),
        publication({
          id: 'pub-old',
          registry_id: undefined,
          host: 'old.example.com',
          repository: 'team/project_1',
        }),
      ],
    });
    expect(
      within(dialog).getByText('old.example.com/team/project_1:stable'),
    ).toBeInTheDocument();
    await user.click(switchOf(dialog, 'old.example.com'));
    expect(
      within(dialog).getByText(
        'This registry was removed, so saving only forgets the publication here. The tag stays in the registry.',
      ),
    ).toBeInTheDocument();
  });

  it('has no registry to publish to until one is added', async () => {
    const { user, router } = renderPiece(
      <PublishButton projectId={PROJECT_ID} versionId={VERSION_ID} />,
      reads({ registryList: [], publications: [] }),
    );
    await user.click(await screen.findByRole('button', { name: 'Publish' }));
    const dialog = await screen.findByRole('dialog');
    expect(
      await within(dialog).findByRole('heading', { name: 'No registries yet' }),
    ).toBeInTheDocument();
    await user.click(
      within(dialog).getByRole('link', { name: 'Go to Registries' }),
    );
    await waitFor(() =>
      expect(router.state.location.pathname).toBe('/registries'),
    );
  });

  it('says why the registries could not be read, and tries again', async () => {
    let fail = true;
    const { user } = renderPiece(
      <PublishButton projectId={PROJECT_ID} versionId={VERSION_ID} />,
      [
        http.get(api('/registries'), () =>
          fail
            ? refusal(409, 'secret_key_invalid')
            : HttpResponse.json({ registries, secret_store: 'keyring' }),
        ),
        ...reads(),
      ],
    );
    await user.click(await screen.findByRole('button', { name: 'Publish' }));
    const dialog = await screen.findByRole('dialog');
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('Couldn’t load the registries');
    expect(alert).toHaveTextContent(
      'NEBI_SECRETS_KEY can’t be used to read the stored secrets.',
    );
    fail = false;
    await user.click(within(dialog).getByRole('button', { name: 'Try again' }));
    expect(
      await within(dialog).findByRole('switch', { name: 'Quay' }),
    ).toBeInTheDocument();
  });

  it('is not offered on a version that is on the server only', async () => {
    renderPiece(
      <PublishButton projectId={PROJECT_ID} versionId={VERSION_ID} />,
      reads({ versionOver: { sync_state: 'server_only' } }),
    );
    await screen.findByRole('banner');
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByRole('button', { name: 'Publish' })).toBeNull();
  });

  it('Cancel changes nothing and gives focus back', async () => {
    const { dialog, user } = await openDialog();
    await user.click(switchOf(dialog, 'Quay'));
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(screen.getByRole('button', { name: 'Publish' })).toHaveFocus();
    // Opened again, it starts from what is published.
    await user.click(screen.getByRole('button', { name: 'Publish' }));
    const again = await screen.findByRole('dialog');
    expect(
      await within(again).findByRole('switch', { name: 'Quay' }),
    ).not.toBeChecked();
  });
});
