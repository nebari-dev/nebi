import { describe, expect, it } from 'vitest';
import { subjectName } from './format';

describe('subjectName', () => {
  it('marks the signed-in user by ID, not by name', () => {
    const sam = { kind: 'user' as const, id: 'u-sam', name: 'sam' };
    expect(subjectName(sam, 'u-sam')).toBe('sam (you)');
    expect(subjectName(sam, 'u-other')).toBe('sam');
    expect(subjectName(sam, undefined)).toBe('sam');
    expect(
      subjectName({ kind: 'group', id: 'u-sam', name: 'sam' }, 'u-sam'),
    ).toBe('sam (group)');
  });
});
