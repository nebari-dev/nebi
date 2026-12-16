// Sample answers of the client API for the Server page's tests, shaped as
// the prototype's sample data (c22).
import { HttpResponse, http } from 'msw';
import type { Schemas } from '@/api/types';
import { api } from '@/test/render';

const MINUTE = 60_000;
const ago = (ms: number) => new Date(Date.now() - ms).toISOString();

export const signedIn: Schemas['api.ServerConnection'] = {
  url: 'https://nebi.openteams.ai',
  auth: 'oidc',
  signed_in_as: 'sam.garcia',
  user_id: 'u-sam.garcia',
  username: 'sam.garcia',
  auth_expired: false,
  unreachable_since: undefined,
  projects_synced_at: ago(2 * MINUTE),
};

const user = (name: string) => ({
  kind: 'user' as const,
  id: `u-${name}`,
  name,
});

export const serverProjects: Schemas['api.ServerProject'][] = [
  {
    id: 'sp-jatic',
    name: 'jatic-cosmos',
    role: 'view',
    owners: [
      user('priya.shah'),
      user('jordan.lee'),
      user('alex.kim'),
      { kind: 'group', id: 'g-ml', name: 'ml-platform' },
    ],
    latest_version_id: 'a1b2c3d4e5f6',
    latest_description: 'Added torchvision 0.20',
    latest_pushed_by: 'priya.shah',
    latest_pushed_by_id: 'u-priya.shah',
    latest_pushed_at: ago(26 * 60 * MINUTE),
    version_count: 3,
    local_projects: [],
  },
  {
    id: 'sp-ml',
    name: 'ml-baseline',
    role: 'edit',
    owners: [user('alex.kim')],
    latest_version_id: 'b2c3d4e5f6a7',
    latest_description: 'Pinned numpy below 2.1',
    latest_pushed_by: 'alex.kim',
    latest_pushed_by_id: 'u-alex.kim',
    latest_pushed_at: ago(120 * MINUTE),
    version_count: 2,
    local_projects: [],
  },
  {
    id: 'sp-oci',
    name: 'oci_registry',
    role: 'owner',
    owners: [user('sam.garcia')],
    latest_version_id: 'c3d4e5f6a7b8',
    latest_description: 'Added scipy for the new solver',
    latest_pushed_by: 'sam.garcia',
    latest_pushed_by_id: 'u-sam.garcia',
    latest_pushed_at: ago(5 * 24 * 60 * MINUTE),
    version_count: 4,
    local_projects: [{ id: 'local-oci', name: 'oci_registry' }],
  },
  {
    id: 'sp-p1',
    name: 'Project_1',
    role: 'owner',
    owners: [user('sam.garcia')],
    latest_version_id: 'd4e5f6a7b8c9',
    latest_description: 'Bumped Python to 3.12',
    latest_pushed_by: 'alex.kim',
    latest_pushed_by_id: 'u-alex.kim',
    latest_pushed_at: ago(3 * 24 * 60 * MINUTE),
    version_count: 6,
    local_projects: [
      { id: 'local-p1', name: 'Project_1' },
      { id: 'local-p1-copy', name: 'Project_1_copy' },
    ],
  },
];

export const localProjects: Schemas['api.ProjectSummary'][] = [
  { id: 'local-oci', name: 'oci_registry', state: 'installed' },
  { id: 'local-p1', name: 'Project_1', state: 'installed' },
  { id: 'local-p1-copy', name: 'Project_1_copy', state: 'not_installed' },
  { id: 'local-sandbox', name: 'sandbox', state: 'installed' },
];

/** The handlers of a connected Server page with the sample list. */
export function connectedHandlers(
  connection: Schemas['api.ServerConnection'] = signedIn,
  projects = serverProjects,
) {
  return [
    http.get(api('/server'), () =>
      HttpResponse.json({ connection, linked_projects: 3 }),
    ),
    http.get(api('/server/projects'), ({ request }) => {
      const params = new URL(request.url).searchParams;
      const search = params.get('search') ?? '';
      const matching = sortedAs(
        params.get('sort') ?? 'name_asc',
        projects.filter((p) =>
          (p.name ?? '').toLowerCase().includes(search.trim().toLowerCase()),
        ),
      );
      // The cursor of this stand-in is the index the page starts at.
      const start = Number(params.get('cursor') ?? 0);
      const end = start + Number(params.get('limit') ?? 100);
      return HttpResponse.json({
        projects: matching.slice(start, end),
        synced_at: connection.projects_synced_at,
        next_cursor: end < matching.length ? String(end) : '',
      });
    }),
    http.get(api('/projects'), () =>
      HttpResponse.json({ projects: localProjects }),
    ),
  ];
}

/** The projects in the order of GET /server/projects's sort. */
function sortedAs(
  sort: string,
  projects: Schemas['api.ServerProject'][],
): Schemas['api.ServerProject'][] {
  const name = (p: Schemas['api.ServerProject']) =>
    (p.name ?? '').toLowerCase();
  const pushed = (p: Schemas['api.ServerProject']) =>
    p.latest_pushed_at ? Date.parse(p.latest_pushed_at) : null;
  return [...projects].sort((a, b) => {
    if (sort.startsWith('pushed_')) {
      const [x, y] = [pushed(a), pushed(b)];
      if (x === null || y === null) return x === y ? 0 : x === null ? 1 : -1;
      return sort === 'pushed_newest' ? y - x : x - y;
    }
    const order = name(a) < name(b) ? -1 : name(a) > name(b) ? 1 : 0;
    return sort === 'name_desc' ? -order : order;
  });
}
