import { describe, expect, it } from 'vitest';
import { safeReturnTo, signInPath } from './returnTo';

describe('safeReturnTo', () => {
  it.each([
    ['/projects', '/projects'],
    ['/projects/x?y=1#z', '/projects/x?y=1#z'],
    ['//evil.example/x', null],
    ['/\\evil.example', null],
    ['https://evil.example/', null],
    ['projects', null],
    ['/login', null],
    ['/login?returnTo=/x', null],
    ['/auth/callback?code=1', null],
    ['/loginx', '/loginx'],
    [undefined, null],
  ])('%s is %s', (value, want) => {
    expect(safeReturnTo(value)).toBe(want);
  });
});

describe('signInPath', () => {
  it('leaves out the home page and says why', () => {
    expect(signInPath('/projects')).toBe('/login');
    expect(signInPath('/projects', 'expired')).toBe('/login?reason=expired');
    expect(signInPath('/projects/x?y=1')).toBe(
      `/login?returnTo=${encodeURIComponent('/projects/x?y=1')}`,
    );
    expect(signInPath('//evil.example')).toBe('/login');
  });
});
