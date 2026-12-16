// What the project page derives from the client API's answers: who wrote a
// version, how its date reads, where it is against the server, whether it
// can be deleted, and which tags are dashed. Pure functions, tested in
// model.test.ts; the components only render what these return.
import type { SyncMarkerKind } from '@nebi/ui/components/state-badges';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { versionName } from '@nebi/ui/lib/version-name';
import type { ProjectSync } from '@/api/sync';
import type { Job, ProjectDetail, Version } from '@/api/types';
import { ERROR_TEXT } from '@/lib/errors';

/** A version as the page uses it: the API's, with its ID always set. */
export type PageVersion = Version & { id: string };

/** The versions of the list that have an ID. */
export function withIds(versions: Version[] | undefined): PageVersion[] {
  return (versions ?? []).filter((v): v is PageVersion => !!v.id);
}

/** Whether a version is on this machine (not on the server only). */
export function isLocal(v: Version): boolean {
  return v.sync_state !== 'server_only';
}

/**
 * Whether the version is yours. A version on the server is yours when you
 * pushed it: its pushed_by_id is me, the signed-in user's server user ID.
 * Any other version, or any version while no server is connected, is
 * yours when it was created or recorded here; one pulled or imported from
 * a registry is its author's.
 */
export function isYours(
  v: Pick<Version, 'origin' | 'pushed_by_id'>,
  me: string | undefined,
): boolean {
  if (v.pushed_by_id && me) return v.pushed_by_id === me;
  return v.origin === 'created' || v.origin === 'resolved';
}

/** The initials of a user name for the avatar: sam.garcia gives SG. */
export function initials(name: string | undefined): string {
  const parts = (name ?? '').split(/[\s._@-]+/).filter(Boolean);
  if (parts.length === 0) return '?';
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[1][0]).toUpperCase();
}

/** A version's date in its details header: "15 Dec 2026". */
export function fullDate(iso: string | undefined): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleDateString('en-GB', {
    day: 'numeric',
    month: 'short',
    year: 'numeric',
  });
}

/** The sync marker of a version; none on a project with no server link. */
export function syncMarker(v: Version): SyncMarkerKind | null {
  switch (v.sync_state) {
    case 'on_server':
      return 'on-server';
    case 'ready_to_push':
      return 'not-pushed';
    case 'needs_rebase':
      return 'cannot-push-yet';
    case 'server_only':
      return 'server-only';
    default:
      return null;
  }
}

/** Whether the version is here only: not pushed yet. */
export function isUnpushed(v: Version): boolean {
  return v.sync_state === 'ready_to_push' || v.sync_state === 'needs_rebase';
}

/**
 * The version a page shows when the URL names none: the installed one,
 * else the project's latest, else the first of the list.
 */
export function defaultVersion(
  versions: PageVersion[],
  project: Pick<ProjectDetail, 'latest_version_id'> | undefined,
): PageVersion | undefined {
  return (
    versions.find((v) => v.installed) ??
    versions.find((v) => v.id === project?.latest_version_id) ??
    versions.find(isLocal) ??
    versions[0]
  );
}

/**
 * The version a URL names: a full ID, a tag, or a unique prefix of an ID,
 * as the API resolves it. Undefined when none or several match.
 */
export function findVersion(
  versions: PageVersion[],
  ref: string,
): PageVersion | undefined {
  const exact = versions.find((v) => v.id === ref);
  if (exact) return exact;
  const tagged = versions.find((v) => v.tags?.includes(ref));
  if (tagged) return tagged;
  if (ref.length < 4) return undefined;
  const matches = versions.filter((v) => v.id.startsWith(ref));
  return matches.length === 1 ? matches[0] : undefined;
}

/** Whether no other version of this machine is based on v. */
export function isHead(v: Version, versions: PageVersion[]): boolean {
  return !versions.some((o) => isLocal(o) && o.base_version_id === v.id);
}

/**
 * Why a version cannot be deleted, as the prototype's tooltip says it, or
 * null when it can. A version on the server only has no delete at all.
 */
export function deleteBlockedReason(
  v: Version,
  versions: PageVersion[],
): string | null {
  if (v.sync_state === 'on_server')
    return 'Versions on the server can’t be deleted.';
  if (versions.filter(isLocal).length <= 1)
    return 'A project needs at least one version.';
  if (!isHead(v, versions)) return 'Delete the newer versions first.';
  return null;
}

/** The words of a version's tags for the tooltip of a tag in a row. */
export function tagsTooltip(tags: string[]): string {
  return tags.length === 1 ? `Tag: ${tags[0]}` : `Tags: ${tags.join(', ')}`;
}

/** The tags a person edits: every tag but latest, which is the API's. */
export function editableTags(v: Version): string[] {
  return (v.tags ?? []).filter((t) => t !== 'latest');
}

/** Each tag of the project that a person can put on a version, and where it is. */
export function projectTags(
  versions: PageVersion[],
): { name: string; version: PageVersion }[] {
  const out: { name: string; version: PageVersion }[] = [];
  for (const v of versions) {
    if (!isLocal(v)) continue;
    for (const name of editableTags(v)) out.push({ name, version: v });
  }
  return out.sort((a, b) => a.name.localeCompare(b.name));
}

/**
 * The tags to draw dashed, by name, with their tooltip: a tag changed here
 * on a version the server has waits for a push ("Not pushed."), and a tag
 * changed here and on the server differs ("Tags differ."). A tag changed
 * here on a version that is not pushed looks like any other tag
 * (answer 3 of https://github.com/nebari-dev/nebi/issues/739).
 */
export function dashedTags(
  sync: ProjectSync | undefined,
  versions: PageVersion[],
): Map<string, string> {
  const out = new Map<string, string>();
  if (!sync?.link) return out;
  const byId = new Map(versions.map((v) => [v.id, v]));
  for (const tag of sync.tags ?? []) {
    const name = tag.name ?? '';
    if (!name || !tag.version_id) continue;
    if (tag.state !== 'changed_here' && tag.state !== 'conflict') continue;
    const here = byId.get(tag.version_id);
    if (tag.state === 'changed_here' && here && isUnpushed(here)) continue;
    const prefix = tag.state === 'conflict' ? 'Tags differ.' : 'Not pushed.';
    const serverVersion = tag.server_version_id
      ? byId.get(tag.server_version_id)
      : undefined;
    const where = tag.server_version_id
      ? `On the server, ${name} is on ${versionName(
          serverVersion ?? { id: tag.server_version_id },
        )}.`
      : `The server doesn’t have ${name}.`;
    out.set(name, `${prefix} ${where}`);
  }
  return out;
}

/** Whether the project has a link to the connected server. */
export function isLinked(
  project: Pick<ProjectDetail, 'server_links'> | undefined,
): boolean {
  return (project?.server_links ?? []).some((l) => l.active);
}

/** Whether the project has a job that blocks a new one. */
export function isBusy(state: string | undefined): boolean {
  return (
    state === 'creating' || state === 'installing' || state === 'uninstalling'
  );
}

/** Whether a version matches the rail's search: description, tags, author or ID. */
export function matchesSearch(v: PageVersion, search: string): boolean {
  const q = search.trim().toLowerCase();
  if (!q) return true;
  return (
    v.id.startsWith(q) ||
    (v.description ?? '').toLowerCase().includes(q) ||
    (v.author ?? '').toLowerCase().includes(q) ||
    (v.tags ?? []).some((t) => t.toLowerCase().includes(q))
  );
}

/** A channel's short name: conda-forge for https://conda.anaconda.org/conda-forge/. */
export function channelName(pkg: {
  kind?: string;
  channel?: string;
  index?: string;
}): string {
  if (pkg.kind === 'pypi') return 'pypi';
  const channel = pkg.channel ?? '';
  const parts = channel.replace(/\/+$/, '').split('/');
  return parts[parts.length - 1] || channel;
}

/**
 * What the failed-install banner says of the job (screens/x16): the error
 * map's words for a typed failure, and never pixi's raw output, which is on
 * the job's page. pixi failing is install_failed, whose words are the
 * prototype's "A package download failed while installing." A failure with
 * no code, which pixi did not cause (a file that could not be written, say),
 * gets a sentence that names no cause.
 */
const INSTALL_FAILED_TEXT =
  'The install didn’t finish. See the job’s log for details.';

export function installFailureText(
  job: Pick<Job, 'error_code'> | undefined,
): string {
  return (job?.error_code && ERROR_TEXT[job.error_code]) || INSTALL_FAILED_TEXT;
}

/**
 * Words for the stage of a running install job, with how many packages are
 * in place while it installs: "installing packages (12 of 26)".
 */
export function stageText(
  stage: string | undefined,
  progress?: Job['progress'],
): string {
  switch (stage) {
    case 'lock':
      return 'resolving packages';
    case 'install':
      return progress?.total
        ? `installing packages (${progress.done ?? 0} of ${progress.total})`
        : 'installing packages';
    case 'fetch':
      return 'downloading';
    default:
      return 'starting';
  }
}

/**
 * The package an install put in place last, as the prototype's strip
 * shows it (screens/c14): "numpy 2.1.3 · conda-forge · 7.9 MB", the size
 * left out when the lock records none; a PyPI package reads "six 1.17.0 ·
 * pypi".
 */
export function packageText(
  pkg: NonNullable<Job['progress']>['package'],
): string | null {
  if (!pkg?.name) return null;
  return [
    [pkg.name, pkg.version].filter(Boolean).join(' '),
    channelName({ kind: pkg.kind, channel: pkg.channel }),
    formatBytes(pkg.size),
  ]
    .filter(Boolean)
    .join(' · ');
}
