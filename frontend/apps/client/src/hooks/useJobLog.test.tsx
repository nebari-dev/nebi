import { act, renderHook, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Job } from '@/api/types';
import { server } from '@/test/msw';
import { api, withQueryClient } from '@/test/render';
import { useJobLog } from './useJobLog';

type Listener = (event: MessageEvent<string>) => void;

/** A stand-in EventSource the test drives. */
class FakeEventSource {
  static last: FakeEventSource | undefined;
  static readonly CLOSED = 2;
  readyState = 1;
  url: string;
  onerror: (() => void) | null = null;
  listeners = new Map<string, Listener[]>();
  constructor(url: string) {
    this.url = url;
    FakeEventSource.last = this;
  }
  addEventListener(type: string, listener: Listener) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }
  emit(type: string, data: string) {
    for (const l of this.listeners.get(type) ?? []) {
      l(new MessageEvent(type, { data }));
    }
  }
  close() {
    this.readyState = 2;
  }
}

const job = (status: Job['status']): Job => ({
  id: 'j-1',
  type: 'install',
  status,
});

afterEach(() => {
  vi.unstubAllGlobals();
  FakeEventSource.last = undefined;
});

describe('useJobLog', () => {
  it('follows the stream in the browser, until done', async () => {
    vi.stubGlobal('EventSource', FakeEventSource);
    server.use(
      http.get(api('/capabilities'), () =>
        HttpResponse.json({ folder_picker: false, save_file: false }),
      ),
      http.get(api('/jobs/j-1'), () => HttpResponse.json(job('running'))),
    );
    const { result } = renderHook(() => useJobLog('j-1'), {
      wrapper: withQueryClient(),
    });
    await waitFor(() => expect(FakeEventSource.last).toBeDefined());
    const source = FakeEventSource.last as FakeEventSource;
    expect(new URL(source.url).pathname).toBe('/api/v1/jobs/j-1/logs/stream');
    expect(result.current.mode).toBe('stream');

    act(() => {
      source.emit('skipped', '512');
      source.emit('log', JSON.stringify('Solving environment\n'));
      source.emit('log', JSON.stringify('Installed 25 packages\n'));
    });
    expect(result.current.text).toBe(
      'Solving environment\nInstalled 25 packages\n',
    );
    expect(result.current.skippedBytes).toBe(512);
    expect(result.current.done).toBe(false);

    act(() => source.emit('done', JSON.stringify(job('completed'))));
    expect(result.current.done).toBe(true);
    expect(result.current.job?.status).toBe('completed');
    expect(source.readyState).toBe(FakeEventSource.CLOSED);
  });

  it('polls the job and re-reads the log in the desktop window', async () => {
    const eventSource = vi.fn();
    vi.stubGlobal('EventSource', eventSource);
    let status: Job['status'] = 'running';
    let log = 'Solving environment\n';
    let logReads = 0;
    server.use(
      http.get(api('/capabilities'), () =>
        HttpResponse.json({ folder_picker: true, save_file: true }),
      ),
      http.get(api('/jobs/j-1'), () => HttpResponse.json(job(status))),
      http.get(api('/jobs/j-1/logs'), () => {
        logReads += 1;
        return HttpResponse.text(log);
      }),
    );
    const { result } = renderHook(() => useJobLog('j-1'), {
      wrapper: withQueryClient(),
    });
    await waitFor(() => expect(result.current.text).toBe(log));
    expect(result.current.mode).toBe('poll');
    expect(result.current.done).toBe(false);

    log += 'Installed 25 packages\n';
    status = 'completed';
    await waitFor(() => expect(result.current.done).toBe(true), {
      timeout: 4000,
    });
    expect(result.current.text).toBe(
      'Solving environment\nInstalled 25 packages\n',
    );
    expect(logReads).toBeGreaterThanOrEqual(2);
    expect(eventSource).not.toHaveBeenCalled();
  });
});
