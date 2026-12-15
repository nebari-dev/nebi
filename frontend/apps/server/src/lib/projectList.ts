// What the server UI's project list shows, searches and sorts by
// (https://github.com/nebari-dev/nebi/issues/742, assumption 42, and the
// rules the lists share in https://github.com/nebari-dev/nebi/issues/745).
// Pure functions of the list, the query and the sort: no component state.
import type { Project, Subject, VersionRef } from '@/api/projects';

export type SortKey = 'name' | 'latest';
export type SortDirection = 'asc' | 'desc';
export interface SortState {
  key: SortKey;
  dir: SortDirection;
}

/** The list opens sorted by project name, ascending. */
export const DEFAULT_SORT: SortState = { key: 'name', dir: 'asc' };

/** The short form of a version ID: its first 7 characters. */
export function shortVersionId(id: string): string {
  return id.slice(0, 7);
}

/**
 * The text a version's cell shows: its description, or "Version <short ID>"
 * for a version pushed without one (the server still takes those).
 */
export function versionLabel(version: VersionRef): string {
  const description = version.description?.trim();
  return description || `Version ${shortVersionId(version.id)}`;
}

/** The query as it is matched: spaces around it are ignored. */
export function normalizeQuery(query: string): string {
  return query.trim().toLowerCase();
}

/**
 * The projects whose name holds the query, ignoring case and the spaces
 * around it (745, assumption 5). An empty query keeps every project.
 */
export function filterProjects(projects: Project[], query: string): Project[] {
  const needle = normalizeQuery(query);
  if (!needle) return projects;
  return projects.filter((p) => p.name.toLowerCase().includes(needle));
}

function byName(a: Project, b: Project): number {
  const left = a.name.toLowerCase();
  const right = b.name.toLowerCase();
  if (left !== right) return left < right ? -1 : 1;
  return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

/** Milliseconds since the latest version was pushed, at now. */
function age(project: Project, now: number): number {
  return now - Date.parse(project.latest_version.pushed_at);
}

/**
 * The projects in the sort's order, as a new array.
 *
 * - `name`: the project's name, ignoring case.
 * - `latest`: when the latest version was pushed. Ascending puts the most
 *   recent first, as the prototype's sort by "2 hours ago", "yesterday", …
 *   does.
 *
 * Rows that compare equal are ordered by name, ascending, in both
 * directions (745, assumption 11).
 */
export function sortProjects(
  projects: Project[],
  sort: SortState,
  now = Date.now(),
): Project[] {
  const sign = sort.dir === 'asc' ? 1 : -1;
  return [...projects].sort((a, b) => {
    if (sort.key === 'latest') {
      const diff = age(a, now) - age(b, now);
      if (diff !== 0) return sign * diff;
      return byName(a, b);
    }
    return sign * byName(a, b);
  });
}

/** The next sort after a click on the header of key (745, "Sort"). */
export function nextSort(current: SortState, key: SortKey): SortState {
  if (current.key !== key) return { key, dir: 'asc' };
  return { key, dir: current.dir === 'asc' ? 'desc' : 'asc' };
}

/** The list as the table shows it: filtered first, then sorted. */
export function visibleProjects(
  projects: Project[],
  query: string,
  sort: SortState,
  now = Date.now(),
): Project[] {
  return sortProjects(filterProjects(projects, query), sort, now);
}

/** How many owners the cell names before "+N". */
export const OWNERS_SHOWN = 2;

/**
 * How an owner reads in the list: a user by username, with " (you)" for the
 * caller; a group by its name with " (group)". A user or a group the server
 * no longer has has no name, and reads as "unknown user" or "unknown group".
 */
export function ownerLabel(owner: Subject, callerId: string | undefined) {
  if (owner.kind === 'group') {
    return `${owner.name || 'unknown group'} (group)`;
  }
  const name = owner.name || 'unknown user';
  return owner.id === callerId ? `${name} (you)` : name;
}

/** Who pushed a version, as the "who · when" line says it. */
export function pusherLabel(version: VersionRef, callerId: string | undefined) {
  return version.pushed_by.id === callerId ? 'you' : version.pushed_by.username;
}
