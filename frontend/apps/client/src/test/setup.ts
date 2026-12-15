import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, expect, vi } from 'vitest';
import { resetPendingImports } from '@/features/server-import/pending';
import { useSession } from '@/store/session';
import { useWatchedJobs } from '@/store/watchedJobs';
import { server } from './msw';
import { installRecordingStorage, resetStorage, tokenWrites } from './storage';

installRecordingStorage();
// jsdom does not scroll; the frame scrolls to the top on each new page.
window.scrollTo = () => {};

beforeAll(() => server.listen({ onUnhandledRequest: 'error' }));
afterEach(() => {
  cleanup();
  // No test may leave a token in web storage or a cookie: the page never
  // handles nebi-web's session token (assumption 14).
  expect(tokenWrites()).toEqual([]);
  server.resetHandlers();
  vi.restoreAllMocks();
  useSession.setState({ over: false });
  useWatchedJobs.setState({ jobs: {} });
  resetPendingImports();
  resetStorage();
  window.__NEBI_BASE_PATH__ = undefined;
  window.history.replaceState(null, '', '/');
});
afterAll(() => server.close());
