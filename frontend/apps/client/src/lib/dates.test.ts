import { describe, expect, it } from 'vitest';
import { rowDate } from './dates';

describe('rowDate', () => {
  it('writes a row’s date as the prototype does', () => {
    const now = new Date('2026-12-15T12:00:00Z');
    expect(rowDate('2026-12-15T11:59:30Z', now)).toBe('just now');
    expect(rowDate('2026-12-15T11:40:00Z', now)).toBe('20 min ago');
    expect(rowDate('2026-12-15T09:00:00Z', now)).toBe('3 h ago');
    expect(rowDate('2026-12-02T09:00:00Z', now)).toBe('2 Dec');
    expect(rowDate('2025-08-01T09:00:00Z', now)).toBe('1 Aug 2025');
  });
});
