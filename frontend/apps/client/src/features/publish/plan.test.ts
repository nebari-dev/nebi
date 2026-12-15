import { describe, expect, it } from 'vitest';
import { defaults, harbor, publication, registries } from './fixtures';
import {
  initialChoices,
  isEmptyPlan,
  parseRepositoryAndTag,
  planOf,
  publishRows,
  referenceOf,
} from './plan';
import { shortDay } from './useVersionSummary';

describe('the publish plan', () => {
  const rows = publishRows(defaults.targets, registries, [publication()]);

  it('has a row per registry in the order of the defaults, with its publication', () => {
    expect(rows.map((r) => r.name)).toEqual([
      'GitHub Container Registry',
      'Internal Harbor',
      'Quay',
    ]);
    expect(rows[0]).toMatchObject({ published: true, off: 'unpublish' });
    expect(rows[1]).toMatchObject({ published: false, off: 'forget' });
    expect(referenceOf(rows[2])).toBe('quay.io/nebari/project_1:b6a9d13');
  });

  it('plans nothing until something changes', () => {
    expect(isEmptyPlan(planOf(rows, initialChoices(rows)))).toBe(true);
  });

  it('publishes what is switched on and removes what is switched off', () => {
    const choices = initialChoices(rows);
    choices['r-quay'] = { ...choices['r-quay'], on: true };
    choices['r-ghcr'] = { ...choices['r-ghcr'], on: false };
    const plan = planOf(rows, choices);
    expect(plan.publish.map((p) => p.target)).toEqual([
      { registry_id: 'r-quay', repository: 'nebari/project_1', tag: 'b6a9d13' },
    ]);
    expect(plan.remove.map((r) => r.publication.id)).toEqual(['pub-ghcr']);
  });

  it('leaves a row alone while its publish runs', () => {
    const busy = publishRows(defaults.targets, registries, [
      publication({ status: 'unpublishing' }),
    ]);
    const choices = initialChoices(busy);
    expect(choices['r-ghcr'].on).toBe(false);
    expect(isEmptyPlan(planOf(busy, choices))).toBe(true);
  });

  it('keeps a publication whose registry was removed, to forget it', () => {
    const removed = publishRows(
      defaults.targets,
      [harbor],
      [publication({ registry_id: undefined, id: 'pub-old' })],
    );
    expect(removed.map((r) => [r.key, r.off])).toEqual([
      ['r-harbor', 'forget'],
      ['pub:pub-old', 'forget'],
    ]);
  });

  it('reads repository:tag as the prototype does', () => {
    expect(parseRepositoryAndTag(' nebari/project_1:7f3d2b1 ')).toEqual({
      repository: 'nebari/project_1',
      tag: '7f3d2b1',
    });
    expect(parseRepositoryAndTag('Nebari/x:1')).toBeNull();
    expect(parseRepositoryAndTag('nebari/x')).toBeNull();
    expect(parseRepositoryAndTag('nebari/x:-bad')).toBeNull();
  });

  it('names a day as the prototype does', () => {
    const now = new Date('2026-12-15T12:00:00Z');
    expect(shortDay('2026-12-02T10:00:00Z', now)).toBe('2 Dec');
    expect(shortDay('2025-08-01T10:00:00Z', now)).toBe('1 Aug 2025');
    expect(shortDay(undefined, now)).toBe('');
  });
});
