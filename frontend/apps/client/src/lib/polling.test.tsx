import { focusManager } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { useProjects } from '@/hooks/useProjects';
import { server } from '@/test/msw';
import { api, withQueryClient } from '@/test/render';
import { POLL_INTERVALS, pollFasterWhile } from './polling';

afterEach(() => {
  vi.useRealTimers();
  focusManager.setFocused(undefined);
});

describe('polling', () => {
  it('reads again only while the page is visible', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let reads = 0;
    server.use(
      http.get(api('/projects'), () => {
        reads += 1;
        return HttpResponse.json({ projects: [] });
      }),
    );
    renderHook(() => useProjects(), { wrapper: withQueryClient() });
    await waitFor(() => expect(reads).toBe(1));

    await vi.advanceTimersByTimeAsync(POLL_INTERVALS.idle);
    await waitFor(() => expect(reads).toBe(2));

    focusManager.setFocused(false); // the tab is hidden
    await vi.advanceTimersByTimeAsync(POLL_INTERVALS.idle * 3);
    expect(reads).toBe(2);

    focusManager.setFocused(true);
    await vi.advanceTimersByTimeAsync(POLL_INTERVALS.idle);
    await waitFor(() => expect(reads).toBeGreaterThan(2));
  });

  it('polls faster while a job runs', () => {
    const interval = pollFasterWhile<{ busy: boolean }>((d) => !!d?.busy);
    expect(interval({ state: { data: { busy: true } } })).toBe(
      POLL_INTERVALS.jobRunning,
    );
    expect(interval({ state: { data: { busy: false } } })).toBe(
      POLL_INTERVALS.idle,
    );
    expect(POLL_INTERVALS.jobRunning).toBeLessThan(POLL_INTERVALS.idle);
  });
});
