import { describe, expect, it } from 'vitest';
import { buildGraph } from './graph';
import {
  dashedTags,
  defaultVersion,
  deleteBlockedReason,
  findVersion,
  initials,
  installFailureText,
  isYours,
  matchesSearch,
  type PageVersion,
  packageText,
  stageText,
  syncMarker,
  tagsTooltip,
  withIds,
} from './model';
import { fullId, v1, v2, v3 } from './testing';

const versions = withIds([v3, v2, v1]);

describe('model', () => {
  it('writes initials', () => {
    expect(initials('sam.garcia')).toBe('SG');
    expect(initials('alex')).toBe('AL');
    expect(initials(undefined)).toBe('?');
  });

  it('picks the installed version, else the latest', () => {
    expect(defaultVersion(versions, { latest_version_id: v2.id })?.id).toBe(
      v3.id,
    );
    const none = withIds([{ ...v3, installed: false }, v2, v1]);
    expect(defaultVersion(none, { latest_version_id: v2.id })?.id).toBe(v2.id);
  });

  it('finds a version by ID, tag or unique prefix', () => {
    expect(findVersion(versions, v2.id)?.id).toBe(v2.id);
    expect(findVersion(versions, 'stable')?.id).toBe(v2.id);
    expect(findVersion(versions, 'c73e')?.id).toBe(v1.id);
    expect(findVersion(versions, 'c7')).toBeUndefined();
  });

  it('says why a version can’t be deleted', () => {
    expect(deleteBlockedReason(versions[0], versions)).toBeNull();
    expect(deleteBlockedReason(versions[1], versions)).toBe(
      'Delete the newer versions first.',
    );
    expect(
      deleteBlockedReason({ ...v3, sync_state: 'on_server' }, versions),
    ).toBe('Versions on the server can’t be deleted.');
    expect(deleteBlockedReason(versions[0], [versions[0]])).toBe(
      'A project needs at least one version.',
    );
  });

  it('maps the sync states to markers', () => {
    expect(syncMarker({ sync_state: 'ready_to_push' })).toBe('not-pushed');
    expect(syncMarker({ sync_state: 'needs_rebase' })).toBe('cannot-push-yet');
    expect(syncMarker({ sync_state: 'server_only' })).toBe('server-only');
    expect(syncMarker({ sync_state: 'on_server' })).toBe('on-server');
    expect(syncMarker({})).toBeNull();
  });

  it('writes the tags tooltip', () => {
    expect(tagsTooltip(['stable'])).toBe('Tag: stable');
    expect(tagsTooltip(['prod', 'gpu'])).toBe('Tags: prod, gpu');
  });

  it('searches by description, tag, author and ID prefix', () => {
    const v = versions[1];
    expect(matchesSearch(v, 'python')).toBe(true);
    expect(matchesSearch(v, 'STABLE')).toBe(true);
    expect(matchesSearch(v, 'alex')).toBe(true);
    expect(matchesSearch(v, 'e1b2')).toBe(true);
    expect(matchesSearch(v, 'nope')).toBe(false);
  });
});

describe('dashedTags', () => {
  const linked = (tags: object[]) => ({ link: { id: 'l' }, tags }) as never;
  it('dashes a tag changed here on a version the server has, and a conflict', () => {
    const vs: PageVersion[] = withIds([
      { ...v3, sync_state: 'ready_to_push' },
      { ...v2, sync_state: 'on_server' },
      { ...v1, sync_state: 'on_server' },
    ]);
    const out = dashedTags(
      linked([
        {
          name: 'stable',
          state: 'changed_here',
          version_id: v2.id,
          server_version_id: v1.id,
        },
        { name: 'prod', state: 'conflict', version_id: v1.id },
        { name: 'new', state: 'changed_here', version_id: v3.id },
        { name: 'same', state: 'in_sync', version_id: v1.id },
      ]),
      vs,
    );
    expect(out.get('stable')).toBe(
      'Not pushed. On the server, stable is on “Initial project creation” (c73e19a).',
    );
    expect(out.get('prod')).toBe('Tags differ. The server doesn’t have prod.');
    // A tag on a version that is not pushed looks like any other.
    expect(out.has('new')).toBe(false);
    expect(out.has('same')).toBe(false);
  });

  it('names a server version this machine doesn’t have by its short ID', () => {
    const out = dashedTags(
      linked([
        {
          name: 'prod',
          state: 'conflict',
          version_id: v1.id,
          server_version_id: `4a2e9f1${'0'.repeat(57)}`,
        },
      ]),
      withIds([{ ...v1, sync_state: 'on_server' }]),
    );
    expect(out.get('prod')).toBe(
      'Tags differ. On the server, prod is on (4a2e9f1).',
    );
  });

  it('dashes nothing without a link', () => {
    expect(dashedTags(undefined, versions).size).toBe(0);
  });
});

describe('buildGraph', () => {
  it('draws one lane, dashed below the unpushed versions', () => {
    const g = buildGraph(
      withIds([
        { ...v3, sync_state: 'ready_to_push' },
        { ...v2, sync_state: 'on_server' },
        { ...v1, sync_state: 'on_server' },
      ]),
    );
    expect(g.get(v3.id)).toMatchObject({
      lanes: 1,
      hollow: true,
      above: null,
      below: 'dashed',
    });
    expect(g.get(v2.id)).toMatchObject({
      lanes: 1,
      hollow: false,
      above: 'dashed',
      below: 'solid',
    });
    expect(g.get(v1.id)).toMatchObject({ above: 'solid', below: null });
  });

  it('draws every version hollow with dashed lines in a project with no link', () => {
    const g = buildGraph(withIds([v3, v2, v1]), false);
    expect(g.get(v3.id)).toMatchObject({
      lanes: 1,
      hollow: true,
      above: null,
      below: 'dashed',
    });
    expect(g.get(v2.id)).toMatchObject({
      hollow: true,
      above: 'dashed',
      below: 'dashed',
    });
    expect(g.get(v1.id)).toMatchObject({
      hollow: true,
      above: 'dashed',
      below: null,
    });
  });

  it('splits in two lanes when the server has versions this machine doesn’t', () => {
    const s = {
      ...v2,
      id: fullId('5e5e5e5'),
      sync_state: 'server_only' as const,
    };
    const g = buildGraph(
      withIds([
        { ...v3, sync_state: 'needs_rebase' },
        s,
        { ...v2, sync_state: 'on_server' },
        { ...v1, sync_state: 'on_server' },
      ]),
    );
    expect(g.get(v3.id)).toMatchObject({
      lanes: 2,
      dotLane: 1,
      hollow: true,
      below: 'dashed',
    });
    expect(g.get(s.id)).toMatchObject({
      dotLane: 0,
      pass: 'dashed',
      above: null,
      below: 'solid',
    });
    expect(g.get(v2.id)).toMatchObject({
      dotLane: 0,
      join: true,
      above: 'solid',
    });
    expect(g.get(v1.id)).toMatchObject({ join: false, below: null });
  });
});

describe('installFailureText', () => {
  it('says what failed when the job has a code, and names no cause otherwise', () => {
    expect(installFailureText({ error_code: 'install_failed' })).toBe(
      'A package download failed while installing.',
    );
    expect(installFailureText({})).toBe(
      'The install didn’t finish. See the job’s log for details.',
    );
  });
});

describe('isYours', () => {
  it('takes a version on the server by who pushed it, by ID', () => {
    const pushed = { origin: 'created' as const, pushed_by_id: 'u-sam' };
    expect(isYours(pushed, 'u-sam')).toBe(true);
    // Made here, but pushed by whoever was signed in then.
    expect(isYours(pushed, 'u-alex')).toBe(false);
    expect(isYours({ origin: 'pulled', pushed_by_id: 'u-sam' }, 'u-sam')).toBe(
      true,
    );
  });

  it('takes any other version by where it came from', () => {
    expect(isYours({ origin: 'created' }, 'u-sam')).toBe(true);
    expect(isYours({ origin: 'resolved' }, undefined)).toBe(true);
    expect(isYours({ origin: 'registry' }, 'u-sam')).toBe(false);
    // No server connection: who pushed it cannot be matched.
    expect(
      isYours({ origin: 'created', pushed_by_id: 'u-sam' }, undefined),
    ).toBe(true);
  });
});

describe('the install strip', () => {
  it('counts the packages in place while it installs', () => {
    expect(stageText('install', { done: 12, total: 26 })).toBe(
      'installing packages (12 of 26)',
    );
    expect(stageText('install')).toBe('installing packages');
    expect(stageText('lock', { done: 1, total: 2 })).toBe('resolving packages');
  });

  it('names the package put in place last, as the prototype does', () => {
    expect(
      packageText({
        name: 'numpy',
        version: '2.1.3',
        kind: 'conda',
        channel: 'https://conda.anaconda.org/conda-forge/',
        size: 7_900_000,
      }),
    ).toBe('numpy 2.1.3 · conda-forge · 7.9\u00a0MB');
    expect(
      packageText({
        name: 'libfake',
        version: '1.0.0',
        kind: 'conda',
        channel: 'https://conda.anaconda.org/conda-forge/',
        size: null,
      }),
    ).toBe('libfake 1.0.0 · conda-forge');
    expect(
      packageText({
        name: 'six',
        version: '1.17.0',
        kind: 'pypi',
        channel: '',
        size: null,
      }),
    ).toBe('six 1.17.0 · pypi');
    expect(packageText(null)).toBeNull();
  });
});
