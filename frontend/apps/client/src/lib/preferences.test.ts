import { describe, expect, it, vi } from 'vitest';
import { resetStorage, tokenWrites, writes } from '@/test/storage';
import { markTourSeen, resetTours, tourSeen } from './preferences';

describe('preferences', () => {
  it('keeps the tours seen in localStorage, and nothing token-shaped', () => {
    expect(tourSeen('projects')).toBe(false);
    markTourSeen('projects');
    markTourSeen('jobs');
    expect(tourSeen('projects')).toBe(true);
    expect(tourSeen('server')).toBe(false);
    expect(writes.map((w) => w.area)).toEqual(['localStorage', 'localStorage']);
    expect(tokenWrites()).toEqual([]);
    resetTours();
    expect(tourSeen('projects')).toBe(false);
  });

  it('keeps a tour seen for the page’s life when storage is off', () => {
    vi.spyOn(window.localStorage, 'getItem').mockImplementation(() => {
      throw new Error('storage is off');
    });
    vi.spyOn(window.localStorage, 'setItem').mockImplementation(() => {
      throw new Error('storage is off');
    });
    expect(tourSeen('project')).toBe(false);
    markTourSeen('project');
    expect(tourSeen('project')).toBe(true);
    resetTours();
    expect(tourSeen('project')).toBe(false);
  });
});

describe('the token check of every test', () => {
  it('catches a token written to storage or a cookie', () => {
    window.sessionStorage.setItem('x', 'eyJhbGciOiJIUzI1NiJ9.e30.sig');
    // biome-ignore lint/suspicious/noDocumentCookie: proves the recorder sees a cookie write.
    document.cookie = 'session=secret-token';
    expect(tokenWrites(['secret-token']).map((w) => w.area)).toEqual([
      'sessionStorage',
      'cookie',
    ]);
    // Forget them, so the check after this test passes.
    resetStorage();
    // biome-ignore lint/suspicious/noDocumentCookie: removes the test's cookie.
    document.cookie = 'session=; expires=Thu, 01 Jan 1970 00:00:00 GMT';
    writes.length = 0;
  });
});
