import { describe, expect, it } from 'vitest';
import {
  dateTime,
  EMPTY,
  formatDuration,
  jobDuration,
  jobProjectName,
  listedStart,
  logWithError,
  relativeTime,
} from './format';

// Local times, so the expectations hold in any time zone.
const at = (y: number, mo: number, d: number, h: number, mi: number, s = 0) =>
  new Date(y, mo - 1, d, h, mi, s);
const iso = (date: Date) => date.toISOString();

describe('the Jobs pages’ times', () => {
  const now = at(2026, 12, 15, 14, 0).getTime();

  it('says how long ago, as the prototype does', () => {
    expect(relativeTime(iso(at(2026, 12, 15, 13, 59, 30)), now)).toBe(
      'Just now',
    );
    expect(relativeTime(iso(at(2026, 12, 15, 13, 30)), now)).toBe('30 min ago');
    expect(relativeTime(iso(at(2026, 12, 15, 12, 50)), now)).toBe('1 hour ago');
    expect(relativeTime(iso(at(2026, 12, 15, 9, 0)), now)).toBe('5 hours ago');
    expect(relativeTime(iso(at(2026, 12, 14, 9, 0)), now)).toBe('Yesterday');
    expect(relativeTime(iso(at(2026, 12, 12, 9, 0)), now)).toBe('12 Dec');
  });

  it('writes a date and time', () => {
    expect(dateTime(iso(at(2026, 12, 15, 9, 4)))).toBe('15 Dec, 09:04');
  });

  it('writes a duration', () => {
    expect(formatDuration(42_000)).toBe('42s');
    expect(formatDuration(72_000)).toBe('1m 12s');
    expect(formatDuration(3_900_000)).toBe('1h 05m');
    expect(formatDuration(-5)).toBe('0s');
  });

  it('measures a job from its start, to its end or to now', () => {
    const started = iso(at(2026, 12, 15, 13, 59, 0));
    expect(jobDuration({ started_at: started }, now)).toBe('1m 00s');
    expect(
      jobDuration(
        { started_at: started, finished_at: iso(at(2026, 12, 15, 13, 59, 42)) },
        now,
      ),
    ).toBe('42s');
    expect(jobDuration({}, now)).toBeNull();
  });

  it('lists a queued job by when it was queued', () => {
    expect(listedStart({ created_at: 'c' })).toBe('c');
    expect(listedStart({ created_at: 'c', started_at: 's' })).toBe('s');
  });
});

describe('the Jobs pages’ words', () => {
  it('writes an empty cell as the projects list does, an em dash', () => {
    expect(EMPTY).toBe('\u2014');
  });

  it('names a job’s project, marked once it is gone, or “Deleted project” with no name', () => {
    expect(jobProjectName({ project_name: 'alpha' }, false)).toBe('alpha');
    expect(jobProjectName({ project_name: 'alpha' }, true)).toBe(
      'alpha (deleted)',
    );
    expect(jobProjectName({}, true)).toBe('Deleted project');
  });

  it('ends a failed job’s log with its error, unless the log has it', () => {
    const failed = { status: 'failed' as const, error: 'exit status 1' };
    expect(logWithError('a\n', failed)).toBe('a\n[nebi] exit status 1\n');
    expect(logWithError('a', failed)).toBe('a\n[nebi] exit status 1\n');
    expect(logWithError('', failed)).toBe('[nebi] exit status 1\n');
    expect(logWithError('pixi: exit status 1\n', failed)).toBe(
      'pixi: exit status 1\n',
    );
    expect(logWithError('a\n', { status: 'completed' })).toBe('a\n');
    expect(logWithError('a\n', { status: 'failed' })).toBe('a\n');
  });
});
