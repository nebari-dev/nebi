// What the projects list shows and how it searches and sorts, as pure
// functions of GET /projects, the search text and the sort
// (https://github.com/nebari-dev/nebi/issues/745). Nothing here renders or
// fetches, so it is tested without a page.

import { compareSizes } from '@nebi/ui/lib/format-bytes';
import { versionIdName } from '@nebi/ui/lib/version-name';
import type { ProjectSummary, VersionBrief } from '@/api/types';
import type { SortDirection } from '@/store/listState';

/** The six columns of the list, each with a sort key (745, "Sort keys"). */
export const SORT_COLUMNS = [
  'name',
  'installedVersion',
  'environment',
  'size',
  'serverProject',
  'serverStatus',
] as const;

export type SortColumn = (typeof SORT_COLUMNS)[number];

export interface ProjectsSort {
  column: SortColumn;
  direction: SortDirection;
}

/** The order the list opens in: Project name, ascending. */
export const DEFAULT_SORT: ProjectsSort = { column: 'name', direction: 'asc' };

/** The sort the store holds, or the default when it holds none or another. */
export function readSort(
  stored: { column: string; direction: SortDirection } | null,
): ProjectsSort {
  if (stored && (SORT_COLUMNS as readonly string[]).includes(stored.column)) {
    return stored as ProjectsSort;
  }
  return DEFAULT_SORT;
}

/** A click on a header: the active column flips, another sorts ascending. */
export function nextSort(current: ProjectsSort, column: SortColumn) {
  if (current.column === column) {
    return {
      column,
      direction: current.direction === 'asc' ? 'desc' : 'asc',
    } as ProjectsSort;
  }
  return { column, direction: 'asc' } as ProjectsSort;
}

/**
 * The project's link to the connected server: the one with active true
 * (assumption 9 of 745). A link to another server does not show.
 */
export function activeLink(project: ProjectSummary) {
  return project.server_links?.find((link) => link.active);
}

/** The Server project cell: the active link's name on the server, or null. */
export function serverProjectName(project: ProjectSummary): string | null {
  return activeLink(project)?.server_project_name || null;
}

/**
 * The text the Installed version cell shows for a version: its
 * description, or "Version (<short ID>)" for a version that has none.
 */
export function versionText(version: VersionBrief): string {
  const description = (version.description ?? '').trim();
  return description || `Version ${versionIdName(version.id ?? '')}`;
}

/** The installed version, or null when nothing is installed. */
export function installedVersion(project: ProjectSummary): VersionBrief | null {
  return project.installed_version?.id ? project.installed_version : null;
}

/**
 * The project as its row shows it while an install started from the row
 * runs: the API clears installed_version until the install ends, and the
 * row keeps the version it had (screens/x03). Only for the install that
 * job runs: once the project is not installing, or runs another job, the
 * project is as the API says.
 */
export function withKeptInstall(
  project: ProjectSummary,
  kept: { version: VersionBrief; jobId: string } | undefined,
): ProjectSummary {
  if (
    !kept ||
    project.state !== 'installing' ||
    project.job_id !== kept.jobId ||
    installedVersion(project)
  ) {
    return project;
  }
  return { ...project, installed_version: kept.version };
}

/**
 * The size the Installed size column shows and sorts by: the project
 * folder's size while a version is installed, and while the row keeps the
 * version it had during an install from the row; else none. A project with
 * nothing installed has a folder too, but no installed size.
 */
export function installedSize(project: ProjectSummary): number | null {
  const shows =
    project.state === 'installed' ||
    (project.state === 'installing' && !!installedVersion(project));
  return shows ? (project.size_bytes ?? null) : null;
}

/** The sync states that show "Needs attention" (assumption 33 of 740, 10 of 745). */
const ATTENTION_STATES = new Set(['diverged', 'gone', 'denied', 'unknown']);

/**
 * Why a row needs attention, as its tooltip says it, or null when it does
 * not. The reasons, first match wins: deleted on the server, access
 * removed, versions out of sync, tags that differ, and a state that could
 * not be read.
 */
export function attentionReason(project: ProjectSummary): string | null {
  const state = project.sync_state;
  if (!ATTENTION_STATES.has(state ?? '') && !project.tag_conflict) return null;
  const name = serverProjectName(project) ?? project.name ?? '';
  switch (state) {
    case 'gone':
      return `${name} was deleted on the server. Versions on this machine are kept.`;
    case 'denied':
      return `You no longer have access to ${name} on the server. Versions on this machine are kept.`;
    case 'diverged':
      return `Out of sync with ${name} on the server. Open the project to choose what to do with your unpushed versions.`;
    case 'unknown':
      return 'Nebi couldn’t read where this project is relative to the server. Open the project to see why.';
    default:
      return `Tags differ from ${name} on the server. Open the project to choose which to keep.`;
  }
}

/** The Environment column's order of states (assumption 7 of 745). */
const STATE_ORDER = [
  'installed',
  'installing',
  'uninstalling',
  'creating',
  'not_installed',
  'install_failed',
  'lock_failed',
];

function stateRank(state: string | undefined): number {
  const rank = STATE_ORDER.indexOf(state ?? '');
  return rank === -1 ? STATE_ORDER.length : rank;
}

/** Compares two values that may be missing: a missing one sorts last. */
function compareMaybe<T>(
  a: T | null,
  b: T | null,
  direction: 1 | -1,
  compare: (a: T, b: T) => number,
): number {
  if (a === null && b === null) return 0;
  if (a === null) return 1;
  if (b === null) return -1;
  return compare(a, b) * direction;
}

const compareText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const lower = (text: string | null) =>
  text === null ? null : text.toLowerCase();
const nameOf = (project: ProjectSummary) => (project.name ?? '').toLowerCase();

/** Compares two rows under one column, missing values last both ways. */
function compareColumn(
  column: SortColumn,
  a: ProjectSummary,
  b: ProjectSummary,
  direction: 1 | -1,
): number {
  switch (column) {
    case 'name':
      return compareText(nameOf(a), nameOf(b)) * direction;
    case 'installedVersion': {
      const text = (p: ProjectSummary) => {
        const version = installedVersion(p);
        return version ? versionText(version).toLowerCase() : null;
      };
      return compareMaybe(text(a), text(b), direction, compareText);
    }
    case 'environment':
      return (stateRank(a.state) - stateRank(b.state)) * direction;
    case 'size':
      return compareSizes(installedSize(a), installedSize(b), direction);
    case 'serverProject':
      return compareMaybe(
        lower(serverProjectName(a)),
        lower(serverProjectName(b)),
        direction,
        compareText,
      );
    case 'serverStatus': {
      const group = (p: ProjectSummary) => (attentionReason(p) ? 0 : 1);
      return (group(a) - group(b)) * direction;
    }
  }
}

/**
 * The rows the list shows: the projects whose name holds the search text,
 * ignoring case and the spaces around it, sorted by the column. Rows that
 * compare equal are ordered by name, ascending, in both directions.
 */
export function visibleProjects(
  projects: readonly ProjectSummary[],
  search: string,
  sort: ProjectsSort,
): ProjectSummary[] {
  const query = search.trim().toLowerCase();
  const direction = sort.direction === 'asc' ? 1 : -1;
  return projects
    .filter((project) => nameOf(project).includes(query))
    .sort(
      (a, b) =>
        compareColumn(sort.column, a, b, direction) ||
        compareText(nameOf(a), nameOf(b)),
    );
}
