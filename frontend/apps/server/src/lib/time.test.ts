import { describe, expect, it } from 'vitest';
import { formatAgo } from './time';

const now = new Date(2026, 11, 15, 12, 0, 0);
const ago = (ms: number) => new Date(now.getTime() - ms);
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;

describe('formatAgo', () => {
  it('says the time as the prototype does', () => {
    expect(formatAgo(ago(10_000), now)).toBe('just now');
    expect(formatAgo(ago(MIN), now)).toBe('1 minute ago');
    expect(formatAgo(ago(5 * MIN), now)).toBe('5 minutes ago');
    expect(formatAgo(ago(HOUR), now)).toBe('1 hour ago');
    expect(formatAgo(ago(2 * HOUR), now)).toBe('2 hours ago');
    expect(formatAgo(ago(DAY + HOUR), now)).toBe('yesterday');
    expect(formatAgo(ago(3 * DAY), now)).toBe('3 days ago');
  });

  it('gives the date from a week back, with the year when it is another', () => {
    expect(formatAgo(new Date(2026, 10, 12, 9, 0), now)).toBe('12 Nov');
    expect(formatAgo(new Date(2026, 8, 2, 9, 0), now)).toBe('2 Sep');
    expect(formatAgo(new Date(2025, 10, 12, 9, 0), now)).toBe('12 Nov 2025');
  });

  it('reads a time ahead of this clock as just now, and an ISO string', () => {
    expect(formatAgo(new Date(now.getTime() + HOUR), now)).toBe('just now');
    expect(formatAgo(ago(2 * HOUR).toISOString(), now)).toBe('2 hours ago');
  });
});
