import { describe, expect, it } from 'vitest';
import type { ProjectSummary } from '@/api/types';
import {
  attentionReason,
  DEFAULT_SORT,
  nextSort,
  type ProjectsSort,
  readSort,
  type SortColumn,
  serverProjectName,
  versionText,
  visibleProjects,
} from './listModel';

const hex = (c: string) => c.repeat(64);

// Loosely typed: the API's enums arrive as plain strings in tests.
function project(name: string, extra: Record<string, unknown> = {}) {
  return {
    id: `id-${name}`,
    name,
    path: `/home/me/${name}`,
    state: 'not_installed',
    server_links: [],
    sync_state: 'not_linked',
    tag_conflict: false,
    size_bytes: null,
    installed_version: null,
    ...extra,
  } as unknown as ProjectSummary;
}

const linked = (serverName: string, active = true) => ({
  server_links: [
    {
      id: 'l',
      server_url: 'https://nebi.example.org',
      server_project_id: 's',
      server_project_name: serverName,
      status: 'ok',
      active,
    },
  ],
  sync_state: 'in_sync',
});

const installed = (description: string, c = 'a') => ({
  state: 'installed',
  installed_version: {
    id: hex(c),
    description,
    tags: [],
    created_at: '2026-12-01T10:00:00Z',
  },
});

const names = (rows: ProjectSummary[]) => rows.map((p) => p.name);
const sorted = (
  rows: ProjectSummary[],
  column: SortColumn,
  direction: 'asc' | 'desc',
) => names(visibleProjects(rows, '', { column, direction }));

describe('search', () => {
  const rows = [
    project('ml-baseline'),
    project('ML_Forecast'),
    project('sandbox'),
  ];

  it('matches the name, ignoring case and the spaces around the query', () => {
    expect(names(visibleProjects(rows, '  ml ', DEFAULT_SORT))).toEqual([
      'ml-baseline',
      'ML_Forecast',
    ]);
    expect(names(visibleProjects(rows, 'BOX', DEFAULT_SORT))).toEqual([
      'sandbox',
    ]);
  });

  it('matches every row for an empty or blank query, and none for no match', () => {
    expect(visibleProjects(rows, '   ', DEFAULT_SORT)).toHaveLength(3);
    expect(visibleProjects(rows, 'zzz', DEFAULT_SORT)).toEqual([]);
  });

  it('matches the local name only, not the path or the server name', () => {
    const rowsWithOthers = [
      project('alpha', { path: '/home/me/beta', ...linked('beta') }),
    ];
    expect(visibleProjects(rowsWithOthers, 'beta', DEFAULT_SORT)).toEqual([]);
  });

  it('filters first, then sorts', () => {
    expect(
      names(visibleProjects(rows, 'ml', { column: 'name', direction: 'desc' })),
    ).toEqual(['ML_Forecast', 'ml-baseline']);
  });
});

describe('the sort state', () => {
  it('opens on Project name, ascending', () => {
    expect(readSort(null)).toEqual({ column: 'name', direction: 'asc' });
    expect(readSort({ column: 'nonsense', direction: 'desc' })).toEqual(
      DEFAULT_SORT,
    );
  });

  it('flips the active column and sorts another ascending', () => {
    const byName: ProjectsSort = { column: 'name', direction: 'asc' };
    expect(nextSort(byName, 'name')).toEqual({
      column: 'name',
      direction: 'desc',
    });
    expect(nextSort({ column: 'size', direction: 'desc' }, 'name')).toEqual(
      byName,
    );
  });
});

describe('sort keys', () => {
  it('sorts Project name ignoring case', () => {
    const rows = [project('beta'), project('Alpha'), project('gamma')];
    expect(sorted(rows, 'name', 'asc')).toEqual(['Alpha', 'beta', 'gamma']);
    expect(sorted(rows, 'name', 'desc')).toEqual(['gamma', 'beta', 'Alpha']);
  });

  it('sorts Installed version by description, with nothing installed last both ways', () => {
    const rows = [
      project('a', installed('Pinned numpy', 'a')),
      project('b'),
      project('c', installed('added seaborn', 'c')),
      project('d', installed('', 'd')),
    ];
    // "" shows as "Version (ddddddd)", which sorts by that text.
    expect(sorted(rows, 'installedVersion', 'asc')).toEqual([
      'c',
      'a',
      'd',
      'b',
    ]);
    expect(sorted(rows, 'installedVersion', 'desc')).toEqual([
      'd',
      'a',
      'c',
      'b',
    ]);
  });

  it('sorts Environment by state in the order of assumption 7', () => {
    const states = [
      'lock_failed',
      'install_failed',
      'not_installed',
      'creating',
      'uninstalling',
      'installing',
      'installed',
    ];
    const rows = states.map((state, i) => project(`p${i}`, { state }));
    expect(
      visibleProjects(rows, '', {
        column: 'environment',
        direction: 'asc',
      }).map((p) => p.state),
    ).toEqual([...states].reverse());
    expect(
      visibleProjects(rows, '', {
        column: 'environment',
        direction: 'desc',
      }).map((p) => p.state),
    ).toEqual(states);
  });

  it('sorts Installed size by bytes, with no size last both ways', () => {
    const rows = [
      project('a', { size_bytes: 2_000 }),
      project('b', { size_bytes: null }),
      project('c', { size_bytes: 10 }),
      project('d', { size_bytes: 0 }),
    ];
    expect(sorted(rows, 'size', 'asc')).toEqual(['d', 'c', 'a', 'b']);
    expect(sorted(rows, 'size', 'desc')).toEqual(['a', 'c', 'd', 'b']);
  });

  it('sorts Server project by the active link’s name, with none last both ways', () => {
    const rows = [
      project('a', linked('Zeta')),
      project('b'),
      project('c', linked('alpha')),
      project('d', linked('other', false)),
    ];
    expect(sorted(rows, 'serverProject', 'asc')).toEqual(['c', 'a', 'b', 'd']);
    expect(sorted(rows, 'serverProject', 'desc')).toEqual(['a', 'c', 'b', 'd']);
  });

  it('sorts Server status in two groups, needing attention first when ascending', () => {
    const rows = [
      project('a', linked('a')),
      project('b', { ...linked('b'), sync_state: 'diverged' }),
      project('c'),
      project('d', { ...linked('d'), tag_conflict: true }),
      project('e', { sync_state: 'unknown' }),
    ];
    expect(sorted(rows, 'serverStatus', 'asc')).toEqual([
      'b',
      'd',
      'e',
      'a',
      'c',
    ]);
    expect(sorted(rows, 'serverStatus', 'desc')).toEqual([
      'a',
      'c',
      'b',
      'd',
      'e',
    ]);
  });

  it('orders equal rows by name, ascending, in both directions', () => {
    const rows = [
      project('c', { size_bytes: 5 }),
      project('A', { size_bytes: 5 }),
      project('b', { size_bytes: 5 }),
    ];
    expect(sorted(rows, 'size', 'asc')).toEqual(['A', 'b', 'c']);
    expect(sorted(rows, 'size', 'desc')).toEqual(['A', 'b', 'c']);
  });
});

describe('what a row shows', () => {
  it('names the active link’s server project, or nothing', () => {
    expect(serverProjectName(project('a', linked('ml')))).toBe('ml');
    expect(serverProjectName(project('a', linked('ml', false)))).toBeNull();
    expect(serverProjectName(project('a'))).toBeNull();
  });

  it('shows a version with no description as Version and its short ID in brackets', () => {
    expect(versionText({ id: hex('f'), description: '  ' })).toBe(
      'Version (fffffff)',
    );
    expect(versionText({ id: hex('f'), description: 'Pinned numpy' })).toBe(
      'Pinned numpy',
    );
  });

  it.each([
    [
      'gone',
      false,
      'ml was deleted on the server. Versions on this machine are kept.',
    ],
    [
      'denied',
      false,
      'You no longer have access to ml on the server. Versions on this machine are kept.',
    ],
    [
      'diverged',
      false,
      'Out of sync with ml on the server. Open the project to choose what to do with your unpushed versions.',
    ],
    [
      'in_sync',
      true,
      'Tags differ from ml on the server. Open the project to choose which to keep.',
    ],
    [
      'unknown',
      false,
      'Nebi couldn’t read where this project is relative to the server. Open the project to see why.',
    ],
  ])(
    'says why a %s project (tag conflict %s) needs attention',
    (state, tagConflict, reason) => {
      expect(
        attentionReason(
          project('local', {
            ...linked('ml'),
            sync_state: state,
            tag_conflict: tagConflict,
          }),
        ),
      ).toBe(reason);
    },
  );

  it.each(['not_linked', 'in_sync', 'ahead', 'behind'])(
    'needs no attention when %s with no tag conflict',
    (state) => {
      expect(
        attentionReason(project('a', { ...linked('a'), sync_state: state })),
      ).toBeNull();
    },
  );
});
