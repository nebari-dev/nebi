// What the compare screen derives from the client API's answers: which two
// versions it compares when the URL names none, how a version reads in a
// picker, the rows of the two side-by-side tables, and the words of the
// change in download size. Pure functions, tested in model.test.ts. The
// diff itself is GET /projects/{id}/compare's (assumption 1 of
// https://github.com/nebari-dev/nebi/issues/741): nothing here decides
// whether a package changed, it only lays out what the API reported.
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { versionName } from '@nebi/ui/lib/version-name';
import type { VersionComparison } from '@/api/compare';
import type { Schemas } from '@/api/types';
import type { VersionPackages, VersionSpec } from '@/api/versions';
import {
  findVersion,
  isUnpushed,
  type PageVersion,
} from '../project-detail/model';

export type RequestedComparison = Schemas['api.RequestedComparison'];
export type PlatformChanges = Schemas['api.PlatformChanges'];
export type ResolvedPackage = Schemas['api.ResolvedPackage'];
export type RequestedPackage = Schemas['api.RequestedPackage'];
export type LockProblem = Schemas['api.LockProblem'];
export type { VersionComparison };

/** How a row of a table differs between the two sides. */
export type Change = 'added' | 'removed' | 'changed' | 'same';

/** One side of a row: a package as that version has it. */
export interface Cell {
  /** The line number of the side, counting only the rows it has. */
  line?: number;
  name: string;
  kind: string;
  /** The version, or the requirement and the version, as text. */
  detail: string;
  /**
   * The download size to show after the detail: a number of bytes, null
   * for a size pixi.lock does not record, absent to show none.
   */
  size?: number | null;
}

/** A row of a side-by-side table: a package on the base and on the to side. */
export interface DiffRow {
  key: string;
  change: Change;
  /** For a changed resolved package: only its build differs. */
  buildOnly?: boolean;
  base: Cell | null;
  to: Cell | null;
}

/**
 * The key a package is matched by, as the API matches it: its kind and
 * its normalized name (PyPI folds case and runs of -, _ and .).
 */
export function packageKey(kind: string | undefined, name: string): string {
  const k = kind || 'conda';
  const n =
    k === 'pypi'
      ? name.toLowerCase().replace(/[-_.]+/g, '-')
      : name.toLowerCase();
  return `${k}:${n}`;
}

/** Conda packages first, then PyPI packages, each by name. */
function byKindAndName(
  a: { kind: string; name: string },
  b: { kind: string; name: string },
): number {
  if (a.kind !== b.kind) return a.kind === 'pypi' ? 1 : -1;
  return a.name.localeCompare(b.name);
}

/** Numbers each side's cells, counting only the rows the side has. */
function numberLines(rows: DiffRow[]): DiffRow[] {
  let base = 0;
  let to = 0;
  return rows.map((row) => ({
    ...row,
    base: row.base ? { ...row.base, line: ++base } : null,
    to: row.to ? { ...row.to, line: ++to } : null,
  }));
}

/** A requirement as the CLI writes it: its one-line spec, or "*". */
function requirementText(p: RequestedPackage): string {
  return p.spec || p.version || '*';
}

/** Resolved versions by package key, of one side's lock. */
export type ResolvedVersions = Map<string, string>;

/**
 * The resolved versions of one environment and platform of a lock: the
 * default environment, else the first, on the platform asked for.
 */
export function resolvedVersions(
  data: VersionPackages | undefined,
  platform: string | undefined,
): ResolvedVersions | undefined {
  const groups = data?.packages ?? [];
  if (groups.length === 0) return undefined;
  const environment = groups.some((g) => g.environment === 'default')
    ? 'default'
    : groups[0]?.environment;
  const group = groups.find(
    (g) =>
      g.environment === environment && (!platform || g.platform === platform),
  );
  if (!group) return undefined;
  return new Map(
    (group.packages ?? []).map((p) => [
      packageKey(p.kind, p.name ?? ''),
      p.version ?? '',
    ]),
  );
}

/**
 * The rows of the requested packages, as the prototype lays them out: every
 * package either pixi.toml requests, side by side, each with the version
 * its lock resolved. A changed row shows the requirement and the resolved
 * version, so it is clear what changed; the others show the resolved
 * version, or the requirement when the lock has none.
 *
 * Which packages were added, removed and changed is the comparison's; the
 * unchanged ones, which the comparison counts and does not list
 * (assumption 11 of https://github.com/nebari-dev/nebi/issues/741), are
 * the rest of the to side's specification.
 */
export function requestedRows(
  requested: RequestedComparison,
  toSpec: VersionSpec | undefined,
  resolvedBase: ResolvedVersions | undefined,
  resolvedTo: ResolvedVersions | undefined,
): DiffRow[] {
  const entries = new Map<
    string,
    {
      name: string;
      kind: string;
      change: Change;
      base?: RequestedPackage;
      to?: RequestedPackage;
    }
  >();
  const add = (
    change: Change,
    list: Schemas['api.RequirementChange'][] | undefined,
  ) => {
    for (const rc of list ?? []) {
      const name = rc.name ?? rc.to?.name ?? rc.base?.name ?? '';
      const kind = rc.kind || 'conda';
      entries.set(packageKey(kind, name), {
        name,
        kind,
        change,
        base: rc.base ?? undefined,
        to: rc.to ?? undefined,
      });
    }
  };
  add('added', requested.added);
  add('removed', requested.removed);
  add('changed', requested.changed);
  for (const dep of toSpec?.dependencies ?? []) {
    const name = dep.name ?? '';
    const kind = dep.kind || 'conda';
    const key = packageKey(kind, name);
    if (entries.has(key)) continue;
    entries.set(key, { name, kind, change: 'same', base: dep, to: dep });
  }

  const cell = (
    key: string,
    name: string,
    kind: string,
    change: Change,
    p: RequestedPackage | undefined,
    resolved: ResolvedVersions | undefined,
  ): Cell | null => {
    if (!p) return null;
    const version = resolved?.get(key);
    const requirement = requirementText(p);
    let detail: string;
    if (change === 'changed') {
      detail = version ? `${requirement} · ${version}` : requirement;
    } else {
      detail = version || p.version || p.spec || '*';
    }
    return { name: p.name || name, kind, detail };
  };

  const rows = [...entries.entries()]
    .map(([key, e]) => ({ key, ...e }))
    .sort(byKindAndName)
    .map(
      (e): DiffRow => ({
        key: e.key,
        change: e.change,
        base: cell(e.key, e.name, e.kind, e.change, e.base, resolvedBase),
        to: cell(e.key, e.name, e.kind, e.change, e.to, resolvedTo),
      }),
    );
  return numberLines(rows);
}

/** A resolved package's version, "-" when the lock records none. */
function resolvedText(p: ResolvedPackage | undefined, withBuild = false) {
  const version = p?.version || '-';
  return withBuild && p?.build ? `${version} · ${p.build}` : version;
}

/**
 * The rows of the resolved packages of one environment and platform that
 * differ: added and removed ones with their download size, changed ones
 * with both versions, and the build too when only the build changed.
 * Unchanged packages are counted, not listed.
 */
export function resolvedRows(pc: PlatformChanges): DiffRow[] {
  const rows: (DiffRow & { kind: string; name: string })[] = [];
  for (const p of pc.added ?? []) {
    const name = p.name ?? '';
    const kind = p.kind || 'conda';
    rows.push({
      key: packageKey(kind, name),
      kind,
      name,
      change: 'added',
      base: null,
      to: { name, kind, detail: resolvedText(p), size: p.size ?? null },
    });
  }
  for (const p of pc.removed ?? []) {
    const name = p.name ?? '';
    const kind = p.kind || 'conda';
    rows.push({
      key: packageKey(kind, name),
      kind,
      name,
      change: 'removed',
      base: { name, kind, detail: resolvedText(p), size: p.size ?? null },
      to: null,
    });
  }
  for (const c of pc.changed ?? []) {
    const name = c.name ?? c.to?.name ?? '';
    const kind = c.kind || 'conda';
    const buildOnly = !!c.build_only;
    rows.push({
      key: packageKey(kind, name),
      kind,
      name,
      change: 'changed',
      buildOnly,
      base: {
        name: c.base?.name || name,
        kind,
        detail: resolvedText(c.base, buildOnly),
      },
      to: {
        name: c.to?.name || name,
        kind,
        detail: resolvedText(c.to, buildOnly),
      },
    });
  }
  return rows.sort(byKindAndName).map(({ kind: _k, name: _n, ...row }) => row);
}

/**
 * Whether every package left out of the change in download size was added:
 * no removed package and no changed package lacks a size. Then the change
 * is a lower bound, and only then is it worded "at least". The CLI's
 * onlyAddedUnknown (internal/client/cli/project_version_compare.go).
 */
export function onlyAddedUnknown(pc: PlatformChanges): boolean {
  const known = (p: ResolvedPackage | undefined) => typeof p?.size === 'number';
  return (
    (pc.removed ?? []).every(known) &&
    (pc.changed ?? []).every((c) => known(c.base) && known(c.to))
  );
}

/** A change in bytes with its sign: "+1.2 MB", "−512 B". */
export function signedBytes(n: number): string {
  return n < 0 ? `−${formatBytes(-n)}` : `+${formatBytes(n)}`;
}

/**
 * The change in download size of one environment and platform, by the rules
 * of https://github.com/nebari-dev/nebi/issues/736 as the CLI words them:
 * a size pixi.lock does not record is never counted as 0; "at least" only
 * when every package left out was added (onlyAddedUnknown); otherwise the
 * line says how many packages it does not count; and with no recorded size
 * among the packages that differ, no number.
 */
export function sizeChangeText(pc: PlatformChanges): string {
  const counts = pc.counts ?? {};
  const differ =
    (counts.added ?? 0) + (counts.removed ?? 0) + (counts.changed ?? 0);
  const unknown = pc.unknown_sizes ?? 0;
  const change = pc.download_size_change ?? 0;
  if (unknown === 0 && change === 0) return 'Download size: unchanged.';
  if (unknown === 0) return `Download size change: ${signedBytes(change)}.`;
  if (unknown >= differ) {
    return 'Download size change: not recorded. pixi.lock has no size for the packages that differ.';
  }
  const missing =
    unknown === 1
      ? `1 of ${differ} packages that differ has no recorded size`
      : `${unknown} of ${differ} packages that differ have no recorded size`;
  if (onlyAddedUnknown(pc)) {
    return `Download size change: at least ${signedBytes(change)}. ${missing}.`;
  }
  return `Download size change: ${signedBytes(change)}, not counting ${unknown} of ${differ} packages that differ, which have no recorded size.`;
}

/** The counts of a part, as the CLI writes them. */
export function countsText(counts: Schemas['api.ChangeCounts'] | undefined) {
  const c = counts ?? {};
  return `${c.added ?? 0} added, ${c.removed ?? 0} removed, ${c.changed ?? 0} changed, ${c.unchanged ?? 0} unchanged`;
}

/** The platforms the resolved part has entries for, in its order. */
export function comparedPlatforms(cmp: VersionComparison | undefined) {
  const out: string[] = [];
  for (const pc of cmp?.resolved?.platforms ?? []) {
    if (pc.platform && !out.includes(pc.platform)) out.push(pc.platform);
  }
  return out;
}

/** Whether nothing differs between the two versions. */
export function noDifferences(cmp: VersionComparison): boolean {
  const r = cmp.requested ?? {};
  const counts = r.counts ?? {};
  if ((counts.added ?? 0) + (counts.removed ?? 0) + (counts.changed ?? 0) > 0)
    return false;
  if (
    (r.channels_added ?? []).length +
      (r.channels_removed ?? []).length +
      (r.platforms_added ?? []).length +
      (r.platforms_removed ?? []).length >
    0
  )
    return false;
  if (r.other_changes) return false;
  const problems = cmp.resolved?.problems;
  if (problems?.base || problems?.to) return false;
  return (cmp.resolved?.platforms ?? []).every((pc) => {
    const c = pc.counts ?? {};
    return (
      pc.status === 'both' &&
      (c.added ?? 0) + (c.removed ?? 0) + (c.changed ?? 0) === 0
    );
  });
}

/**
 * The two versions to compare when the URL names none, as the prototype
 * picks them: the base is the version Compare was opened from, else the
 * installed one, else the server's latest, else the newest here; the other
 * side is the installed one or the server's latest, whichever is not the
 * base, else the newest other version.
 */
export function defaultPair(
  versions: PageVersion[],
  from: PageVersion | undefined,
): { base: PageVersion | undefined; to: PageVersion | undefined } {
  const installed = versions.find(
    (v) => v.installed && v.sync_state !== 'server_only',
  );
  const serverLatest = versions.find((v) => v.newest_on_server);
  const base =
    from ??
    installed ??
    serverLatest ??
    versions.find((v) => v.sync_state !== 'server_only') ??
    versions[0];
  if (!base) return { base: undefined, to: undefined };
  const to =
    [installed, serverLatest].find((v) => v && v.id !== base.id) ??
    versions.find((v) => v.id !== base.id) ??
    base;
  return { base, to };
}

/**
 * The version a URL parameter names, as GET /projects/{id}/versions/{version}
 * resolves it; undefined when it names none. A missing parameter is null.
 */
export function versionFromParam(
  versions: PageVersion[],
  ref: string | null,
): PageVersion | undefined | null {
  if (!ref) return null;
  return findVersion(versions, ref);
}

/**
 * How a version reads in a picker and a column heading: its name, then
 * what it is to this machine and the server, as the prototype writes it:
 * “Added scipy” (7f3d2b1) · installed, not pushed.
 */
export function versionLabel(v: PageVersion, linked: boolean): string {
  const notes = [
    v.installed && v.sync_state !== 'server_only' && 'installed',
    v.newest_on_server && 'latest on server',
    v.sync_state === 'server_only' && 'not downloaded',
    linked && isUnpushed(v) && 'not pushed',
  ].filter(Boolean);
  const name = versionName(v);
  return notes.length ? `${name} · ${notes.join(', ')}` : name;
}

/** What a side's lock problem says, for a person. */
export function lockProblemText(problem: LockProblem, name: string): string {
  switch (problem.code) {
    case 'missing_lock':
      return `${name} has no pixi.lock.`;
    case 'unsupported_lock_version': {
      const supported = problem.supported_lock_versions ?? [];
      const reads =
        supported.length > 0
          ? ` Nebi reads versions ${supported.join(' and ')}.`
          : '';
      const version = problem.lock_version
        ? ` (version ${problem.lock_version})`
        : '';
      return `The pixi.lock of ${name} is in a format Nebi doesn’t read${version}.${reads}`;
    }
    default:
      return `The pixi.lock of ${name} can’t be read.`;
  }
}
