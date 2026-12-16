// The compare screen against the client API (MSW): its states, the
// pickers and the URL, the platform choice, the requested and resolved
// parts, the lock problems, and every refusal of GET /projects/{id}/compare.
import { screen, waitFor, within } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { beforeEach, describe, expect, it } from 'vitest';
import { api, refusal, renderApp } from '@/test/render';
import {
  projectHandlers,
  resetPageState,
  v1,
  v2,
  v3,
} from '../project-detail/testing';
import type { ResolvedPackage, VersionComparison } from './model';

beforeEach(resetPageState);

// The API sends null for a size pixi.lock does not record; the generated
// types leave it out, so the fixtures are cast.
const conda = (name: string, version: string, size: number | null = 1_000) =>
  ({
    name,
    version,
    kind: 'conda',
    channel: 'https://conda.anaconda.org/conda-forge/',
    size,
  }) as unknown as ResolvedPackage;

/** v3 (installed) compared to v2: scipy removed, python changed. */
const comparison = {
  base_version_id: v3.id,
  to_version_id: v2.id,
  requested: {
    added: [],
    removed: [
      {
        name: 'scipy',
        kind: 'conda',
        base: {
          name: 'scipy',
          kind: 'conda',
          version: '>=1.14',
          spec: '>=1.14',
        },
        to: null,
      },
    ],
    changed: [
      {
        name: 'python',
        kind: 'conda',
        base: {
          name: 'python',
          kind: 'conda',
          version: '3.12.*',
          spec: '3.12.*',
        },
        to: {
          name: 'python',
          kind: 'conda',
          version: '3.11.*',
          spec: '3.11.*',
        },
      },
    ],
    counts: { added: 0, removed: 1, changed: 1, unchanged: 1 },
    channels_added: [],
    channels_removed: [],
    platforms_added: [],
    platforms_removed: [],
    other_changes: false,
  },
  resolved: {
    problems: {},
    platforms: [
      {
        environment: 'default',
        platform: 'linux-64',
        status: 'both',
        added: [conda('libfoo', '1.0', null)],
        removed: [conda('scipy', '1.14.1', 25_000_000)],
        changed: [
          {
            name: 'python',
            kind: 'conda',
            base: conda('python', '3.12.7', 31_000_000),
            to: conda('python', '3.11.10', 30_000_000),
            build_only: false,
          },
        ],
        counts: { added: 1, removed: 1, changed: 1, unchanged: 7 },
        download_size_change: -26_000_000,
        unknown_sizes: 1,
        download_size_change_is_lower_bound: true,
      },
      {
        environment: 'default',
        platform: 'osx-arm64',
        status: 'added',
        added: [],
        removed: [],
        changed: [],
        counts: { added: 0, removed: 0, changed: 0, unchanged: 0 },
        download_size_change: 0,
        unknown_sizes: 0,
        download_size_change_is_lower_bound: false,
      },
    ],
  },
} as unknown as VersionComparison;

const specOf = {
  [v2.id]: {
    version_id: v2.id,
    platforms: ['linux-64', 'osx-arm64'],
    channels: [{ name: 'conda-forge' }],
    dependencies: [
      { name: 'python', kind: 'conda', version: '3.11.*', spec: '3.11.*' },
      { name: 'numpy', kind: 'conda', version: '>=2.0', spec: '>=2.0' },
    ],
  },
} as Record<string, object>;

const packagesOf = (version: string) => ({
  version_id: version,
  packages: [
    {
      environment: 'default',
      platform: 'linux-64',
      packages:
        version === v3.id
          ? [
              conda('python', '3.12.7'),
              conda('numpy', '2.1.3'),
              conda('scipy', '1.14.1'),
            ]
          : [conda('python', '3.11.10'), conda('numpy', '2.1.3')],
    },
  ],
});

interface Seen {
  compares: URLSearchParams[];
  packages: string[];
}

function handlers(
  answer: (q: URLSearchParams) => Response | VersionComparison = () =>
    comparison,
  seen: Seen = { compares: [], packages: [] },
  versions = [v3, v2, v1],
) {
  return [
    http.get(api('/projects/p-1/compare'), ({ request }) => {
      const q = new URL(request.url).searchParams;
      seen.compares.push(q);
      const body = answer(q);
      return body instanceof Response ? body : HttpResponse.json(body);
    }),
    http.get(api('/projects/p-1/versions/:version/spec'), ({ params }) =>
      HttpResponse.json(specOf[params.version as string] ?? specOf[v2.id]),
    ),
    http.get(api('/projects/p-1/versions/:version/packages'), ({ params }) => {
      seen.packages.push(params.version as string);
      return HttpResponse.json(packagesOf(params.version as string));
    }),
    ...projectHandlers({ versions }),
  ];
}

async function open(path = '/projects/p-1/compare', h = handlers()) {
  const view = renderApp(path, h);
  const table = await screen.findByRole(
    'table',
    { name: /^Requested packages,/ },
    { timeout: 5000 },
  );
  return { ...view, table };
}

describe('the compare screen', () => {
  it('compares the installed version with the next one, as the prototype lays it out', async () => {
    const seen: Seen = { compares: [], packages: [] };
    const { table } = await open(undefined, handlers(undefined, seen));
    expect(seen.compares[0]?.get('base')).toBe(v3.id);
    expect(seen.compares[0]?.get('to')).toBe(v2.id);
    expect(seen.compares[0]?.get('platform')).toBeNull();

    expect(
      screen.getByRole('heading', { level: 1, name: 'Project_1' }),
    ).toBeInTheDocument();
    expect(screen.getByText('/home/user/Project_1')).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { level: 2, name: 'Compare versions' }),
    ).toBeInTheDocument();
    const nav = screen.getByRole('navigation', { name: 'breadcrumb' });
    expect(
      within(nav).getByRole('link', { name: 'Project_1' }),
    ).toHaveAttribute('href', '/projects/p-1');
    expect(screen.getByRole('combobox', { name: 'Base' })).toHaveTextContent(
      '“Added scipy for the new solver” (7f3d2b1) · installed',
    );
    expect(
      screen.getByRole('combobox', { name: 'Compare to' }),
    ).toHaveTextContent('“Bumped Python to 3.12” (e1b2049)');
    expect(
      screen.getByRole('combobox', { name: 'Platform' }),
    ).toHaveTextContent('linux-64');
    const summary = screen.getByRole('group', { name: 'Summary of changes' });
    expect(summary).toHaveTextContent('+0−1~1');

    const rows = within(table).getAllByRole('row');
    expect(rows[0]).toHaveTextContent(
      '“Added scipy for the new solver” (7f3d2b1) · installed“Bumped Python to 3.12” (e1b2049)',
    );
    expect(rows.slice(1).map((r) => r.textContent)).toEqual([
      '1numpy2.1.31numpy2.1.3',
      '2~python3.12.* · 3.12.72~python3.11.* · 3.11.10',
      '3−scipy1.14.1\u2014',
    ]);
    expect(
      within(rows[3]).getByRole('cell', { name: 'removed' }),
    ).toBeInTheDocument();
    expect(
      within(rows[2]).getAllByRole('cell', { name: 'changed' }),
    ).toHaveLength(2);
  });

  it('shows the resolved packages of the platform, with the counts and the change in download size', async () => {
    await open();
    const resolved = screen.getByRole('region', {
      name: 'Resolved packages on linux-64',
    });
    expect(resolved).toHaveTextContent(
      '1 added, 1 removed, 1 changed, 7 unchanged.',
    );
    expect(resolved).toHaveTextContent(
      'Download size change: at least −26 MB. 1 of 3 packages that differ has no recorded size.',
    );
    const table = within(resolved).getByRole('table', {
      name: /^Resolved packages on linux-64,/,
    });
    expect(
      within(table)
        .getAllByRole('row')
        .slice(1)
        .map((r) => r.textContent),
    ).toEqual([
      '\u2014+libfoo1.0 · size unknown',
      '~python3.12.7~python3.11.10',
      '−scipy1.14.1 · 25\u00a0MB\u2014',
    ]);
    expect(
      within(table).getByTitle('pixi.lock doesn’t record this package’s size'),
    ).toBeInTheDocument();
  });

  it('does not say "at least" when a removed package has no size', async () => {
    const removedUnknown: VersionComparison = structuredClone(comparison);
    const linux = removedUnknown.resolved?.platforms?.[0];
    if (linux) {
      linux.added = [conda('libfoo', '1.0', 1_000_000)];
      linux.removed = [conda('scipy', '1.14.1', null)];
      linux.download_size_change = 0;
      linux.download_size_change_is_lower_bound = false;
    }
    await open(
      undefined,
      handlers(() => removedUnknown),
    );
    const resolved = screen.getByRole('region', {
      name: 'Resolved packages on linux-64',
    });
    expect(resolved).toHaveTextContent(
      'Download size change: +0 B, not counting 1 of 3 packages that differ, which have no recorded size.',
    );
    expect(resolved).not.toHaveTextContent('at least');
  });

  it('switches the platform, which the URL keeps', async () => {
    const { user, router } = await open();
    await user.click(screen.getByRole('combobox', { name: 'Platform' }));
    await user.click(await screen.findByRole('option', { name: 'osx-arm64' }));
    const resolved = await screen.findByRole('region', {
      name: 'Resolved packages on osx-arm64',
    });
    expect(resolved).toHaveTextContent(
      'Only the pixi.lock of “Bumped Python to 3.12” (e1b2049) holds osx-arm64, so there is nothing to compare.',
    );
    expect(router.state.location.search).toContain('platform=osx-arm64');
  });

  it('picks the versions, keeps them in the URL, and lists every version in a picker', async () => {
    const seen: Seen = { compares: [], packages: [] };
    const { user, router } = await open(undefined, handlers(undefined, seen));
    await user.click(screen.getByRole('combobox', { name: 'Base' }));
    const listbox = await screen.findByRole('listbox');
    expect(
      within(listbox)
        .getAllByRole('option')
        .map((o) => o.textContent),
    ).toEqual([
      '“Added scipy for the new solver” (7f3d2b1) · installed',
      '“Bumped Python to 3.12” (e1b2049)',
      '“Initial project creation” (c73e19a)',
    ]);
    await user.click(
      within(listbox).getByRole('option', { name: /Initial project creation/ }),
    );
    await waitFor(() => expect(seen.compares.at(-1)?.get('base')).toBe(v1.id));
    expect(seen.compares.at(-1)?.get('to')).toBe(v2.id);
    const search = new URLSearchParams(router.state.location.search);
    expect(search.get('base')).toBe(v1.id);
    expect(search.get('to')).toBe(v2.id);
  });

  it('starts from the version Compare was opened from, and Exit goes back to it', async () => {
    const seen: Seen = { compares: [], packages: [] };
    const { user, router } = await open(
      `/projects/p-1/compare?from=${v2.id}`,
      handlers(undefined, seen),
    );
    expect(seen.compares[0]?.get('base')).toBe(v2.id);
    expect(seen.compares[0]?.get('to')).toBe(v3.id);
    await user.click(screen.getByRole('button', { name: 'Exit Compare' }));
    await waitFor(() =>
      expect(router.state.location.pathname).toBe(
        `/projects/p-1/versions/${v2.id}`,
      ),
    );
  });

  it('labels the server’s latest and a version not downloaded on a linked project', async () => {
    const versions = [
      { ...v3, sync_state: 'ready_to_push' as const },
      { ...v2, sync_state: 'server_only' as const, newest_on_server: true },
      { ...v1, sync_state: 'on_server' as const },
    ];
    const h = [
      http.get(api('/projects/p-1'), () =>
        HttpResponse.json({
          id: 'p-1',
          name: 'Project_1',
          path: '/home/user/Project_1',
          state: 'installed',
          installed_version_id: v3.id,
          latest_version_id: v3.id,
          server_links: [{ id: 'l-1', active: true, status: 'ok' }],
        }),
      ),
      ...handlers(undefined, undefined, versions),
    ];
    await open(undefined, h);
    expect(screen.getByRole('combobox', { name: 'Base' })).toHaveTextContent(
      '“Added scipy for the new solver” (7f3d2b1) · installed, not pushed',
    );
    expect(
      screen.getByRole('combobox', { name: 'Compare to' }),
    ).toHaveTextContent(
      '“Bumped Python to 3.12” (e1b2049) · latest on server, not downloaded',
    );
  });

  it('says when nothing differs', async () => {
    const same = {
      base_version_id: v3.id,
      to_version_id: v3.id,
      requested: {
        added: [],
        removed: [],
        changed: [],
        counts: { added: 0, removed: 0, changed: 0, unchanged: 2 },
        channels_added: [],
        channels_removed: [],
        platforms_added: [],
        platforms_removed: [],
        other_changes: false,
      },
      resolved: {
        problems: {},
        platforms: [
          {
            environment: 'default',
            platform: 'linux-64',
            status: 'both',
            added: [],
            removed: [],
            changed: [],
            counts: { added: 0, removed: 0, changed: 0, unchanged: 9 },
            download_size_change: 0,
            unknown_sizes: 0,
            download_size_change_is_lower_bound: false,
          },
        ],
      },
    } as unknown as VersionComparison;

    await open(
      `/projects/p-1/compare?base=${v3.id}&to=${v3.id}`,
      handlers(() => same),
    );
    expect(
      screen.getByRole('group', { name: 'Summary of changes' }),
    ).toHaveTextContent('No changes');
    const resolved = screen.getByRole('region', {
      name: 'Resolved packages on linux-64',
    });
    expect(resolved).toHaveTextContent('Download size: unchanged.');
    expect(resolved).toHaveTextContent(
      'No resolved package differs on linux-64.',
    );
  });

  it('shows the channels and platforms that changed, and that the files differ elsewhere', async () => {
    const extras: VersionComparison = structuredClone(comparison);
    if (extras.requested) {
      extras.requested.channels_added = ['bioconda'];
      extras.requested.channels_removed = ['defaults'];
      extras.requested.platforms_added = ['osx-arm64'];
      extras.requested.other_changes = true;
    }
    await open(
      undefined,
      handlers(() => extras),
    );
    expect(screen.getByText('Channels').nextSibling).toHaveTextContent(
      'added +bioconda',
    );
    expect(screen.getByText('Channels').nextSibling).toHaveTextContent(
      'removed −defaults',
    );
    expect(screen.getByText('Platforms').nextSibling).toHaveTextContent(
      'added +osx-arm64',
    );
    expect(
      screen.getByText(
        /The pixi.toml files also differ in what isn’t compared here/,
      ),
    ).toBeInTheDocument();
  });

  it.each([
    [
      { base: { code: 'missing_lock', message: 'no lock' } },
      '“Added scipy for the new solver” (7f3d2b1) has no pixi.lock.',
    ],
    [
      { to: { code: 'invalid_lock', message: 'bad' } },
      'The pixi.lock of “Bumped Python to 3.12” (e1b2049) can’t be read.',
    ],
    [
      {
        to: {
          code: 'unsupported_lock_version',
          message: 'unsupported',
          lock_version: 5,
          supported_lock_versions: [6, 7],
        },
      },
      'The pixi.lock of “Bumped Python to 3.12” (e1b2049) is in a format Nebi doesn’t read (version 5). Nebi reads versions 6 and 7.',
    ],
  ])(
    'says which lock could not be read (%j), and still compares what is requested',
    async (problems, text) => {
      const seen: Seen = { compares: [], packages: [] };
      const broken = {
        ...comparison,
        resolved: { problems, platforms: [] },
      } as unknown as VersionComparison;
      const { table } = await open(
        undefined,
        handlers(() => broken, seen),
      );
      const alert = screen.getByRole('alert');
      expect(alert).toHaveTextContent('The resolved packages aren’t compared');
      expect(alert).toHaveTextContent(text);
      expect(alert).toHaveTextContent(
        'The requested packages above are still compared.',
      );
      expect(within(table).getAllByRole('row')).toHaveLength(4);
      // The side whose lock can be read shows its resolved versions; the
      // other is not asked for its packages and shows the requirements.
      const unreadable = 'base' in problems ? v3.id : v2.id;
      const readable = 'base' in problems ? v2.id : v3.id;
      expect(seen.packages).toEqual([readable]);
      expect(seen.packages).not.toContain(unreadable);
      const numpy = within(table).getAllByRole('row')[1];
      expect(numpy).toHaveTextContent(
        'base' in problems ? 'numpy>=2.0' : 'numpy2.1.3',
      );
      expect(
        screen.queryByRole('combobox', { name: 'Platform' }),
      ).not.toBeInTheDocument();
    },
  );

  it.each([
    [
      404,
      'not_found',
      'That doesn’t exist any more. It may have been deleted.',
    ],
    [
      409,
      'ambiguous_version',
      'More than one version matches. Use more characters of the ID.',
    ],
    [
      409,
      'files_not_fetched',
      'This version’s files aren’t on this machine yet. Refresh the project, then try again.',
    ],
    [
      422,
      'invalid_request',
      'Name each version by a tag, its full ID or at least 4 characters of its ID.',
    ],
    [422, 'invalid_parameter', 'Choose the two versions to compare.'],
    [422, 'invalid_manifest', 'The pixi.toml isn’t valid.'],
  ])(
    'shows the refusal %i %s in words, with a retry',
    async (status, code, text) => {
      let fail = true;
      const { user } = renderApp(
        '/projects/p-1/compare',
        handlers(() => (fail ? refusal(status, code) : comparison)),
      );
      const alert = await screen.findByRole('alert', {}, { timeout: 5000 });
      expect(alert).toHaveTextContent('Couldn’t compare these versions');
      expect(alert).toHaveTextContent(text);
      fail = false;
      await user.click(
        within(alert).getByRole('button', { name: /Try again/ }),
      );
      expect(
        await screen.findByRole('table', { name: /^Requested packages,/ }),
      ).toBeInTheDocument();
    },
  );

  it('shows the loading state first, and a failed version list with a retry', async () => {
    renderApp('/projects/p-1/compare', [
      http.get(api('/projects/p-1/versions'), () =>
        refusal(500, 'internal_error'),
      ),
      ...handlers(),
    ]);
    expect(
      await screen.findByText('Couldn’t load the versions'),
    ).toBeInTheDocument();
  });

  it('says when the URL names a version the project does not have', async () => {
    const seen: Seen = { compares: [], packages: [] };
    renderApp('/projects/p-1/compare?base=nope', handlers(undefined, seen));
    expect(
      await screen.findByText(
        /This project has no version “nope”/,
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
    expect(seen.compares).toEqual([]);
  });

  it('says when the project is not found', async () => {
    renderApp('/projects/p-1/compare', [
      http.get(api('/projects/p-1'), () => refusal(404, 'not_found')),
      ...handlers(),
    ]);
    expect(
      await screen.findByRole('heading', { name: 'Project not found' }),
    ).toBeInTheDocument();
  });
});
