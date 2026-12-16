import { describe, expect, it } from 'vitest';
import type { Project } from '@/api/projects';
import {
  DEFAULT_SORT,
  filterProjects,
  nextSort,
  ownerLabel,
  pusherLabel,
  sortProjects,
  versionLabel,
  visibleProjects,
} from './projectList';

const NOW = Date.parse('2026-12-15T12:00:00Z');
const ME = 'u-me';

function project(
  name: string,
  minutesAgo: number,
  extra: Partial<Project> = {},
): Project {
  return {
    id: `id-${name}`,
    name,
    owners: [{ kind: 'user', id: ME, name: 'sam.garcia' }],
    role: 'owner',
    latest_version: {
      id: `${name.padEnd(7, 'x')}0000`,
      description: `About ${name}`,
      pushed_by: { id: ME, username: 'sam.garcia' },
      pushed_at: new Date(NOW - minutesAgo * 60_000).toISOString(),
    },
    version_count: 1,
    created_at: new Date(NOW).toISOString(),
    ...extra,
  };
}

const names = (projects: Project[]) => projects.map((p) => p.name);

describe('filterProjects', () => {
  const projects = [
    project('ml-baseline', 1),
    project('nebi-chat', 1),
    project('oci-test', 1),
  ];

  it('matches the name, ignoring case and the spaces around the query', () => {
    expect(names(filterProjects(projects, '  ML-B '))).toEqual(['ml-baseline']);
    expect(names(filterProjects(projects, 'e'))).toEqual([
      'ml-baseline',
      'nebi-chat',
      'oci-test',
    ]);
    expect(names(filterProjects(projects, 'CHAT'))).toEqual(['nebi-chat']);
  });

  it('keeps every project for an empty or blank query', () => {
    expect(filterProjects(projects, '')).toHaveLength(3);
    expect(filterProjects(projects, '   ')).toHaveLength(3);
  });

  it('matches nothing but the name', () => {
    expect(filterProjects(projects, 'About')).toEqual([]);
    expect(filterProjects(projects, 'sam')).toEqual([]);
  });
});

describe('sortProjects', () => {
  const projects = [
    project('oci-test', 60 * 24 * 30),
    project('Alpha', 120),
    project('ml-baseline', 5),
    project('beta', 120),
  ];

  it('sorts by name ignoring case, both ways', () => {
    expect(names(sortProjects(projects, DEFAULT_SORT, NOW))).toEqual([
      'Alpha',
      'beta',
      'ml-baseline',
      'oci-test',
    ]);
    expect(
      names(sortProjects(projects, { key: 'name', dir: 'desc' }, NOW)),
    ).toEqual(['oci-test', 'ml-baseline', 'beta', 'Alpha']);
  });

  it('sorts by the latest push, most recent first when ascending', () => {
    expect(
      names(sortProjects(projects, { key: 'latest', dir: 'asc' }, NOW)),
    ).toEqual(['ml-baseline', 'Alpha', 'beta', 'oci-test']);
  });

  it('orders ties by name, ascending, in both directions', () => {
    expect(
      names(sortProjects(projects, { key: 'latest', dir: 'desc' }, NOW)),
    ).toEqual(['oci-test', 'Alpha', 'beta', 'ml-baseline']);
  });

  it('does not change the list it is given', () => {
    const before = names(projects);
    sortProjects(projects, { key: 'name', dir: 'desc' }, NOW);
    expect(names(projects)).toEqual(before);
  });
});

describe('nextSort', () => {
  it('sorts a new column ascending and flips the active one', () => {
    expect(nextSort(DEFAULT_SORT, 'latest')).toEqual({
      key: 'latest',
      dir: 'asc',
    });
    expect(nextSort(DEFAULT_SORT, 'name')).toEqual({
      key: 'name',
      dir: 'desc',
    });
    expect(nextSort({ key: 'name', dir: 'desc' }, 'name')).toEqual({
      key: 'name',
      dir: 'asc',
    });
  });
});

describe('visibleProjects', () => {
  it('filters first, then sorts', () => {
    const projects = [
      project('b-one', 1),
      project('a-one', 2),
      project('c', 3),
    ];
    expect(
      names(visibleProjects(projects, 'one', { key: 'name', dir: 'asc' }, NOW)),
    ).toEqual(['a-one', 'b-one']);
  });
});

describe('labels', () => {
  it('names a version by its description, or "Version (<short ID>)"', () => {
    const p = project('demo', 1);
    expect(versionLabel(p.latest_version)).toBe('About demo');
    expect(versionLabel({ ...p.latest_version, description: undefined })).toBe(
      'Version (demoxxx)',
    );
    expect(versionLabel({ ...p.latest_version, description: '  ' })).toBe(
      'Version (demoxxx)',
    );
  });

  it('says (you) for the caller and (group) for a group', () => {
    expect(ownerLabel({ kind: 'user', id: ME, name: 'sam.garcia' }, ME)).toBe(
      'sam.garcia (you)',
    );
    expect(ownerLabel({ kind: 'user', id: 'u2', name: 'alex.kim' }, ME)).toBe(
      'alex.kim',
    );
    expect(ownerLabel({ kind: 'group', id: ME, name: 'team-jatic' }, ME)).toBe(
      'team-jatic (group)',
    );
    expect(ownerLabel({ kind: 'user', id: 'u3', name: '' }, ME)).toBe(
      'unknown user',
    );
  });

  it('says "you" for a version the caller pushed', () => {
    const p = project('demo', 1);
    expect(pusherLabel(p.latest_version, ME)).toBe('you');
    expect(pusherLabel(p.latest_version, 'someone-else')).toBe('sam.garcia');
  });
});
