import {
  compareSizes,
  formatBytes,
  formatTotal,
  totalBytes,
} from '@nebi/ui/lib/format-bytes';
import { describe, expect, it } from 'vitest';

describe('formatBytes', () => {
  it('writes sizes as the prototype does', () => {
    expect(formatBytes(980_000_000)).toBe('980 MB');
    expect(formatBytes(1_234_000_000)).toBe('1.2 GB');
    expect(formatBytes(2_100_000_000)).toBe('2.1 GB');
    expect(formatBytes(453_000_000)).toBe('453 MB');
    expect(formatBytes(512)).toBe('512 B');
    expect(formatBytes(1_500)).toBe('1.5 kB');
    expect(formatBytes(999_600_000)).toBe('1 GB');
  });

  it('tells a size of 0 bytes from an unknown size', () => {
    expect(formatBytes(0)).toBe('0 B');
    expect(formatBytes(null)).toBeNull();
    expect(formatBytes(undefined)).toBeNull();
    expect(formatBytes(Number.NaN)).toBeNull();
  });
});

describe('totalBytes and formatTotal', () => {
  it('gives the total as it is when every size is known', () => {
    const total = totalBytes([100_000_000, 112_000_000]);
    expect(total).toEqual({
      bytes: 212_000_000,
      unknown: 0,
      count: 2,
      lowerBound: false,
    });
    expect(formatTotal(total)).toBe('212 MB');
  });

  it('gives a lower bound when some sizes are unknown, never counting them as zero', () => {
    const total = totalBytes([212_000_000, null, undefined, 0]);
    expect(total).toEqual({
      bytes: 212_000_000,
      unknown: 2,
      count: 4,
      lowerBound: true,
    });
    expect(formatTotal(total)).toBe('At least 212 MB');
  });

  it('gives no number when no size is known', () => {
    const total = totalBytes([null, undefined]);
    expect(total).toEqual({
      bytes: null,
      unknown: 2,
      count: 2,
      lowerBound: false,
    });
    expect(formatTotal(total)).toBeNull();
  });
});

describe('compareSizes', () => {
  it('sorts unknown sizes last in both directions', () => {
    const sizes = [5, null, 1, undefined, 3];
    expect([...sizes].sort((a, b) => compareSizes(a, b, 1))).toEqual([
      1,
      3,
      5,
      null,
      undefined,
    ]);
    expect([...sizes].sort((a, b) => compareSizes(a, b, -1))).toEqual([
      5,
      3,
      1,
      null,
      undefined,
    ]);
  });
});
