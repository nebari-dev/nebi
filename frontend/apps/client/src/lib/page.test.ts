import { describe, expect, it } from 'vitest';
import { pageOf } from './page';

describe('pageOf', () => {
  it.each([
    ['/projects', '/projects'],
    ['/projects/p-1', '/projects/p-1'],
    // A version is the project's page with another version selected.
    ['/projects/p-1/versions/4a2e9f1', '/projects/p-1'],
    ['/projects/p-1/versions/new', '/projects/p-1/versions/new'],
    ['/projects/p-1/compare', '/projects/p-1/compare'],
  ])('%s is the page %s', (path, page) => {
    expect(pageOf(path)).toBe(page);
  });
});
