import '@testing-library/jest-dom/vitest';
import { cleanup } from '@testing-library/react';
import { afterAll, afterEach, beforeAll, expect, vi } from 'vitest';
import { setSession } from '@/auth/session';
import { server } from './msw';
import { installRecordingStorage, resetStorage, tokenWrites } from './storage';

installRecordingStorage();

beforeAll(() => server.listen({ onUnhandledRequest: 'error' }));
afterEach(() => {
  cleanup();
  // No test may leave a token in web storage or a cookie.
  expect(tokenWrites()).toEqual([]);
  server.resetHandlers();
  vi.restoreAllMocks();
  setSession(null);
  resetStorage();
  window.__NEBI_BASE_PATH__ = undefined;
  window.history.replaceState(null, '', '/');
});
afterAll(() => server.close());
