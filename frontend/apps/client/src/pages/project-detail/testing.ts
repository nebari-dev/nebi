// Test data of the project page and the new-version page: a project with
// three versions, and the handlers that answer for it. Only the tests
// import this file.
import { HttpResponse, http, type RequestHandler } from 'msw';
import type { ProjectDetail, Version } from '@/api/types';
import type { Publication } from '@/features/publish/plan';
import { api } from '@/test/render';
import type { PageVersion } from './model';
import { useProjectPageState } from './store';

/** A 64-character ID from a 7-character prefix. */
export const fullId = (prefix: string) => prefix.padEnd(64, '0');

const now = new Date();
const daysAgo = (n: number) =>
  new Date(now.getTime() - n * 24 * 60 * 60 * 1000).toISOString();

export const v3: PageVersion = {
  id: fullId('7f3d2b1'),
  project_id: 'p-1',
  base_version_id: fullId('e1b2049'),
  origin: 'created',
  author: 'sam.garcia',
  description: 'Added scipy for the new solver',
  tags: ['latest'],
  installed: true,
  created_at: daysAgo(3),
};
export const v2: PageVersion = {
  id: fullId('e1b2049'),
  project_id: 'p-1',
  base_version_id: fullId('c73e19a'),
  origin: 'registry',
  author: 'alex.kim',
  description: 'Bumped Python to 3.12',
  tags: ['stable'],
  installed: false,
  created_at: daysAgo(6),
};
export const v1: PageVersion = {
  id: fullId('c73e19a'),
  project_id: 'p-1',
  origin: 'created',
  author: 'sam.garcia',
  description: 'Initial project creation',
  tags: ['prod', 'gpu', 'old'],
  installed: false,
  created_at: daysAgo(40),
};

export const project: ProjectDetail = {
  id: 'p-1',
  name: 'Project_1',
  path: '/home/user/Project_1',
  state: 'installed',
  installed_version_id: v3.id,
  latest_version_id: v3.id,
  size_bytes: 1_200_000_000,
  server_links: [],
  version_count: 3,
};

export const spec = {
  version_id: v3.id,
  platforms: ['linux-64', 'linux-aarch64'],
  channels: [{ name: 'conda-forge' }, { name: 'defaults' }],
  dependencies: [
    { name: 'python', kind: 'conda', version: '3.12.*' },
    { name: 'numpy', kind: 'conda', version: '>=2.0' },
    { name: 'ipykernel', kind: 'conda', version: '*' },
  ],
};

export const packages = {
  version_id: v3.id,
  platforms: ['linux-64', 'linux-aarch64'],
  environments: ['default'],
  packages: [
    {
      environment: 'default',
      platform: 'linux-64',
      packages: [
        {
          name: 'python',
          version: '3.12.7',
          kind: 'conda',
          channel: 'https://conda.anaconda.org/conda-forge/',
          size: 31_200_000,
        },
        {
          name: 'numpy',
          version: '2.1.3',
          kind: 'conda',
          channel: 'https://conda.anaconda.org/conda-forge/',
          size: 0,
        },
        {
          name: 'ipykernel',
          version: '6.29.5',
          kind: 'conda',
          channel: 'https://conda.anaconda.org/conda-forge/',
          size: null,
        },
      ],
      download_size: 31_200_000,
      unknown_sizes: 1,
      download_size_is_lower_bound: true,
    },
  ],
};

export const manifest = `[workspace]
name = "Project_1"
channels = ["conda-forge", "defaults"]
platforms = ["linux-64", "linux-aarch64"]

[dependencies]
python = "3.12.*"
numpy = ">=2.0"
ipykernel = "*"
`;

/** The handlers of the project, its versions, and each version's data. */
export function projectHandlers(
  overrides: {
    project?: Partial<ProjectDetail>;
    versions?: Version[];
    publications?: Publication[];
  } = {},
): RequestHandler[] {
  const versions = overrides.versions ?? [v3, v2, v1];
  return [
    http.get(api('/projects/p-1/publications'), () =>
      HttpResponse.json({ publications: overrides.publications ?? [] }),
    ),
    http.get(api('/projects/p-1'), () =>
      HttpResponse.json({ ...project, ...overrides.project }),
    ),
    http.get(api('/projects/p-1/versions'), () =>
      HttpResponse.json({ versions }),
    ),
    http.get(api('/projects/p-1/versions/:version/spec'), () =>
      HttpResponse.json(spec),
    ),
    http.get(api('/projects/p-1/versions/:version/packages'), () =>
      HttpResponse.json(packages),
    ),
    http.get(api('/projects/p-1/versions/:version/pixi.toml'), () =>
      HttpResponse.text(manifest),
    ),
    http.get(api('/projects/p-1/versions/:version/pixi.lock'), () =>
      HttpResponse.text('version: 6\n'),
    ),
    http.get(api('/projects/p-1/working-copy'), () =>
      HttpResponse.json({ status: 'clean' }),
    ),
  ];
}

/** Clears what the page remembers between tests. */
export function resetPageState() {
  useProjectPageState.setState({
    railHidden: false,
    versionSearch: {},
    packagesView: {},
    installs: {},
    deletingVersion: null,
    pushRequest: null,
  });
}
