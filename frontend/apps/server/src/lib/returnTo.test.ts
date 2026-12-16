import { describe, expect, it } from 'vitest';
import { safeReturnTo, signInPath } from './returnTo';

describe('safeReturnTo', () => {
  it.each([
    ['/projects', '/projects'],
    ['/projects/x?y=1#z', '/projects/x?y=1#z'],
    ['//evil.example/x', null],
    ['/\\evil.example', null],
    // A browser drops these, and reads what is left as another origin.
    ['/\t/evil.example/x', null],
    ['/\r/evil.example/x', null],
    ['/\n/evil.example/x', null],
    ['/projects\u0000', null],
    ['/projects\u007f', null],
    ['https://evil.example/', null],
    ['projects', null],
    ['/login', null],
    ['/login?returnTo=/x', null],
    ['/auth/callback?code=1', null],
    ['/loginx', '/loginx'],
    [undefined, null],
  ])('%j is %s', (value, want) => {
    expect(safeReturnTo(value)).toBe(want);
  });

  it('refuses a control character that would leave the origin', () => {
    // The case the checks exist for: the browser itself reads it as
    // another origin.
    expect(new URL('/\t/evil.example/x', window.location.origin).origin).toBe(
      'http://evil.example',
    );
    expect(safeReturnTo('/\t/evil.example/x')).toBeNull();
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
    expect(signInPath('/\t/evil.example')).toBe('/login');
  });
});
