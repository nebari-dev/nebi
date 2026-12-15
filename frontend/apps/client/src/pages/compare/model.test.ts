import { describe, expect, it } from 'vitest';
import type { PageVersion } from '../project-detail/model';
import { v1, v2, v3 } from '../project-detail/testing';
import {
  countsText,
  defaultPair,
  lockProblemText,
  noDifferences,
  onlyAddedUnknown,
  type PlatformChanges,
  packageKey,
  type RequestedComparison,
  type ResolvedPackage,
  requestedRows,
  resolvedRows,
  sizeChangeText,
  type VersionComparison,
  versionLabel,
} from './model';
import { compareUrl, exitUrl } from './url';

// The API sends null for a size pixi.lock does not record; the generated
// types leave it out, so the fixtures are cast.
const pkg = (name: string, version: string, size: number | null = 1_000) =>
  ({ name, version, kind: 'conda', size }) as unknown as ResolvedPackage;

describe('sizeChangeText', () => {
  const platform = (over: Partial<PlatformChanges>): PlatformChanges => ({
    status: 'both',
    added: [],
    removed: [],
    changed: [],
    counts: { added: 0, removed: 0, changed: 0, unchanged: 5 },
    download_size_change: 0,
    unknown_sizes: 0,
    download_size_change_is_lower_bound: false,
    ...over,
  });

  it('says unchanged when nothing changes in size', () => {
    expect(sizeChangeText(platform({}))).toBe('Download size: unchanged.');
  });

  it('gives the change with its sign when every size is known', () => {
    expect(
      sizeChangeText(
        platform({
          added: [pkg('a', '1', 2_500_000)],
          counts: { added: 1, removed: 0, changed: 0, unchanged: 5 },
          download_size_change: 2_500_000,
        }),
      ),
    ).toBe('Download size change: +2.5\u00a0MB.');
    expect(
      sizeChangeText(
        platform({
          removed: [pkg('a', '1', 512)],
          counts: { added: 0, removed: 1, changed: 0, unchanged: 5 },
          download_size_change: -512,
        }),
      ),
    ).toBe('Download size change: −512\u00a0B.');
  });

  it('says "at least" only when every unknown size is of an added package', () => {
    const pc = platform({
      added: [pkg('a', '1', 1_000_000), pkg('libfake', '1', null)],
      counts: { added: 2, removed: 0, changed: 0, unchanged: 5 },
      download_size_change: 1_000_000,
      unknown_sizes: 1,
      download_size_change_is_lower_bound: true,
    });
    expect(onlyAddedUnknown(pc)).toBe(true);
    expect(sizeChangeText(pc)).toBe(
      'Download size change: at least +1\u00a0MB. 1 of 2 packages that differ has no recorded size.',
    );
  });

  it('says what it does not count when a removed or changed size is unknown', () => {
    const removed = platform({
      added: [pkg('a', '1', 1_000_000)],
      removed: [pkg('b', '1', null)],
      counts: { added: 1, removed: 1, changed: 0, unchanged: 5 },
      download_size_change: 1_000_000,
      unknown_sizes: 1,
      download_size_change_is_lower_bound: true,
    });
    expect(onlyAddedUnknown(removed)).toBe(false);
    expect(sizeChangeText(removed)).toBe(
      'Download size change: +1\u00a0MB, not counting 1 of 2 packages that differ, which have no recorded size.',
    );
    const changed = platform({
      added: [pkg('a', '1', 1_000_000)],
      changed: [
        {
          name: 'c',
          kind: 'conda',
          base: pkg('c', '1', null),
          to: pkg('c', '2', 10),
          build_only: false,
        },
      ],
      counts: { added: 1, removed: 0, changed: 1, unchanged: 5 },
      download_size_change: 1_000_000,
      unknown_sizes: 1,
      download_size_change_is_lower_bound: true,
    });
    expect(onlyAddedUnknown(changed)).toBe(false);
  });

  it('gives no number when no package that differs has a size', () => {
    expect(
      sizeChangeText(
        platform({
          added: [pkg('a', '1', null), pkg('b', '1', null)],
          counts: { added: 2, removed: 0, changed: 0, unchanged: 5 },
          unknown_sizes: 2,
          download_size_change_is_lower_bound: true,
        }),
      ),
    ).toBe(
      'Download size change: not recorded. pixi.lock has no size for the packages that differ.',
    );
  });

  it('never reads a size of 0 as unknown', () => {
    const pc = platform({
      removed: [pkg('a', '1', 0)],
      counts: { added: 0, removed: 1, changed: 0, unchanged: 5 },
    });
    expect(onlyAddedUnknown(pc)).toBe(true);
    expect(sizeChangeText(pc)).toBe('Download size: unchanged.');
  });
});

describe('requestedRows', () => {
  const requested = {
    added: [
      {
        name: 'requests',
        kind: 'conda',
        base: null,
        to: { name: 'requests', kind: 'conda', version: '*', spec: '' },
      },
    ],
    removed: [
      {
        name: 'Scikit_Learn',
        kind: 'pypi',
        base: {
          name: 'Scikit_Learn',
          kind: 'pypi',
          version: '>=1',
          spec: '>=1',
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
          version: '3.11.*',
          spec: '3.11.*',
        },
        to: {
          name: 'python',
          kind: 'conda',
          version: '3.12.*',
          spec: '3.12.*',
        },
      },
    ],
    counts: { added: 1, removed: 1, changed: 1, unchanged: 1 },
  } as unknown as RequestedComparison;

  const toSpec = {
    dependencies: [
      {
        name: 'python',
        kind: 'conda' as const,
        version: '3.12.*',
        spec: '3.12.*',
      },
      { name: 'numpy', kind: 'conda' as const, version: '>=2', spec: '>=2' },
      { name: 'requests', kind: 'conda' as const, version: '*', spec: '' },
    ],
  };

  it('lays out every requested package side by side, conda first, by name', () => {
    const rows = requestedRows(
      requested,
      toSpec,
      new Map([
        ['conda:python', '3.11.10'],
        ['conda:numpy', '2.1.3'],
      ]),
      new Map([
        ['conda:python', '3.12.7'],
        ['conda:numpy', '2.1.3'],
        ['conda:requests', '2.32.3'],
      ]),
    );
    expect(
      rows.map((r) => [
        r.change,
        r.base && `${r.base.line} ${r.base.name} ${r.base.detail}`,
        r.to && `${r.to.line} ${r.to.name} ${r.to.detail}`,
      ]),
    ).toEqual([
      ['same', '1 numpy 2.1.3', '1 numpy 2.1.3'],
      ['changed', '2 python 3.11.* · 3.11.10', '2 python 3.12.* · 3.12.7'],
      ['added', null, '3 requests 2.32.3'],
      ['removed', '3 Scikit_Learn >=1', null],
    ]);
  });

  it('shows the requirement where a lock has no version for a package', () => {
    const rows = requestedRows(requested, toSpec, undefined, undefined);
    expect(rows.find((r) => r.key === 'conda:python')?.to?.detail).toBe(
      '3.12.*',
    );
    expect(rows.find((r) => r.key === 'conda:requests')?.to?.detail).toBe('*');
  });
});

describe('resolvedRows', () => {
  it('lists what differs, with sizes on added and removed packages and the build on a build-only change', () => {
    const rows = resolvedRows({
      status: 'both',
      added: [pkg('zlib', '1.3', null)],
      removed: [pkg('scipy', '1.14.1', 25_000_000)],
      changed: [
        {
          name: 'numpy',
          kind: 'conda',
          base: { ...pkg('numpy', '2.1.3'), build: 'py312_0' },
          to: { ...pkg('numpy', '2.1.3'), build: 'py312_1' },
          build_only: true,
        },
      ],
    });
    expect(
      rows.map((r) => [r.change, r.buildOnly ?? false, r.base, r.to]),
    ).toEqual([
      [
        'changed',
        true,
        { name: 'numpy', kind: 'conda', detail: '2.1.3 · py312_0' },
        { name: 'numpy', kind: 'conda', detail: '2.1.3 · py312_1' },
      ],
      [
        'removed',
        false,
        { name: 'scipy', kind: 'conda', detail: '1.14.1', size: 25_000_000 },
        null,
      ],
      [
        'added',
        false,
        null,
        { name: 'zlib', kind: 'conda', detail: '1.3', size: null },
      ],
    ]);
  });
});

describe('packageKey', () => {
  it('folds a PyPI name as the API matches it', () => {
    expect(packageKey('pypi', 'Scikit_Learn')).toBe('pypi:scikit-learn');
    expect(packageKey('conda', 'Scikit_Learn')).toBe('conda:scikit_learn');
    expect(packageKey(undefined, 'numpy')).toBe('conda:numpy');
  });
});

describe('defaultPair', () => {
  const linked = (v: PageVersion, over: Partial<PageVersion>) => ({
    ...v,
    ...over,
  });

  it('compares the installed version with the server’s latest', () => {
    const latest = linked(v2, {
      sync_state: 'on_server',
      newest_on_server: true,
    });
    const pair = defaultPair(
      [linked(v3, { sync_state: 'ready_to_push' }), latest, v1],
      undefined,
    );
    expect(pair.base?.id).toBe(v3.id);
    expect(pair.to?.id).toBe(v2.id);
  });

  it('starts from the version Compare was opened from', () => {
    const pair = defaultPair([v3, v2, v1], v1);
    expect(pair.base?.id).toBe(v1.id);
    expect(pair.to?.id).toBe(v3.id);
  });

  it('compares with the next version when nothing else is labelled', () => {
    const pair = defaultPair([v3, v2, v1], undefined);
    expect([pair.base?.id, pair.to?.id]).toEqual([v3.id, v2.id]);
    expect(defaultPair([v3], undefined).to?.id).toBe(v3.id);
    expect(defaultPair([], undefined)).toEqual({
      base: undefined,
      to: undefined,
    });
  });
});

describe('versionLabel', () => {
  it('names the version and what it is, as the prototype does', () => {
    expect(versionLabel({ ...v3, sync_state: 'ready_to_push' }, true)).toBe(
      '“Added scipy for the new solver” (7f3d2b1) · installed, not pushed',
    );
    expect(
      versionLabel(
        { ...v2, sync_state: 'server_only', newest_on_server: true },
        true,
      ),
    ).toBe(
      '“Bumped Python to 3.12” (e1b2049) · latest on server, not downloaded',
    );
    expect(versionLabel(v1, false)).toBe(
      '“Initial project creation” (c73e19a)',
    );
  });
});

describe('the rest', () => {
  it('words counts and lock problems', () => {
    expect(
      countsText({ added: 1, removed: 0, changed: 2, unchanged: 40 }),
    ).toBe('1 added, 0 removed, 2 changed, 40 unchanged');
    expect(lockProblemText({ code: 'missing_lock' }, '“A” (1234567)')).toBe(
      '“A” (1234567) has no pixi.lock.',
    );
    expect(
      lockProblemText(
        {
          code: 'unsupported_lock_version',
          lock_version: 5,
          supported_lock_versions: [6, 7],
        },
        '“A” (1234567)',
      ),
    ).toBe(
      'The pixi.lock of “A” (1234567) is in a format Nebi doesn’t read (version 5). Nebi reads versions 6 and 7.',
    );
    expect(lockProblemText({ code: 'invalid_lock' }, '“A” (1234567)')).toBe(
      'The pixi.lock of “A” (1234567) can’t be read.',
    );
  });

  it('knows when nothing differs', () => {
    const same: VersionComparison = {
      requested: {
        added: [],
        removed: [],
        changed: [],
        counts: { added: 0, removed: 0, changed: 0, unchanged: 3 },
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
            status: 'both',
            platform: 'linux-64',
            counts: { added: 0, removed: 0, changed: 0, unchanged: 9 },
          },
        ],
      },
    };
    expect(noDifferences(same)).toBe(true);
    expect(
      noDifferences({
        ...same,
        requested: { ...same.requested, other_changes: true },
      }),
    ).toBe(false);
    expect(
      noDifferences({
        ...same,
        resolved: {
          problems: { base: { code: 'missing_lock' } },
          platforms: [],
        },
      }),
    ).toBe(false);
  });

  it('builds the URL and where Exit goes', () => {
    expect(compareUrl('p-1')).toBe('/projects/p-1/compare');
    expect(compareUrl('p-1', { from: 'abc', base: 'abc', to: 'def' })).toBe(
      '/projects/p-1/compare?from=abc&base=abc&to=def',
    );
    const exit = (q: string) => exitUrl('p-1', new URLSearchParams(q));
    expect(exit('')).toBe('/projects/p-1');
    expect(exit('from=abc')).toBe('/projects/p-1/versions/abc');
    expect(exit('from=abc&back=%2Fprojects%2Fp-1%3Fchoose%3D1')).toBe(
      '/projects/p-1?choose=1',
    );
    expect(exit('back=%2F%2Fevil.example')).toBe('/projects/p-1');
    expect(exit('back=%2Fprojects%2Fp-2')).toBe('/projects/p-1');
  });
});
