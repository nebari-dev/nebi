// The host bridge in the app: it posts nebi:job-completed to the parent of
// a framed page, to the allowed origins only, for each job that completes
// while the page is open (https://github.com/nebari-dev/nebi/issues/746,
// assumptions 20 and 24).
import { act, screen, waitFor } from '@testing-library/react';
import { HttpResponse, http } from 'msw';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Job } from '@/api/types';
import { jobKeys } from '@/hooks/useJobs';
import { api, refusal, renderApp } from '@/test/render';
import { hostBridgeJobsKey } from './hooks';

const job = (
  id: string,
  status: Job['status'],
  type: Job['type'] = 'install',
): Job => ({
  id,
  type,
  status,
  project_id: `project-${id}`,
  project_name: 'ml-baseline',
  created_at: '2026-12-15T10:00:00Z',
});

/** Makes the page framed; returns the parent's postMessage. */
function framed() {
  const postMessage = vi.fn();
  vi.spyOn(window, 'parent', 'get').mockReturnValue({
    postMessage,
  } as unknown as Window);
  return postMessage;
}

function capabilities(allowed_origins: string[]) {
  return http.get(api('/capabilities'), () =>
    HttpResponse.json({
      folder_picker: false,
      save_file: false,
      allowed_origins,
    }),
  );
}

/**
 * GET /jobs answers the current list, as often as it is read: the poll
 * reads it too, so the list moves on only when the test says, with next().
 */
function jobLists(...lists: Job[][]) {
  const reads = { count: 0 };
  let current = 0;
  const handler = http.get(api('/jobs'), () => {
    reads.count += 1;
    return HttpResponse.json({ jobs: lists[current], next_cursor: '' });
  });
  const next = () => {
    current = Math.min(current + 1, lists.length - 1);
  };
  return { handler, reads, next };
}

async function openProjects() {
  await screen.findByRole('heading', { level: 1, name: 'Projects' });
}

afterEach(() => vi.restoreAllMocks());

describe('the host bridge', () => {
  it('posts nebi:job-completed to each allowed origin when a job completes, and to no other', async () => {
    const postMessage = framed();
    const { handler, reads, next } = jobLists(
      [job('a', 'running'), job('old', 'completed')],
      [
        job('b', 'completed', 'create'),
        job('a', 'completed'),
        job('f', 'failed'),
        job('old', 'completed'),
      ],
    );
    const { queryClient } = renderApp('/projects', [
      capabilities(['https://hub.example.com', 'http://localhost:8888']),
      handler,
    ]);
    await openProjects();
    await waitFor(() =>
      expect(queryClient.getQueryData(hostBridgeJobsKey)).toBeDefined(),
    );
    // The first list, read once or polled again: nothing has completed.
    await act(() => queryClient.invalidateQueries({ queryKey: jobKeys.all }));
    expect(postMessage).not.toHaveBeenCalled();

    next();
    await act(() => queryClient.invalidateQueries({ queryKey: jobKeys.all }));
    await waitFor(() => expect(postMessage).toHaveBeenCalledTimes(4));
    const create = {
      type: 'nebi:job-completed',
      jobType: 'create',
      status: 'completed',
      projectId: 'project-b',
    };
    const install = {
      type: 'nebi:job-completed',
      jobType: 'install',
      status: 'completed',
      projectId: 'project-a',
    };
    expect(postMessage.mock.calls).toEqual([
      [create, 'https://hub.example.com'],
      [create, 'http://localhost:8888'],
      [install, 'https://hub.example.com'],
      [install, 'http://localhost:8888'],
    ]);
    // No message names a project, a path or anything but IDs and types.
    for (const [message] of postMessage.mock.calls) {
      expect(Object.keys(message).sort()).toEqual([
        'jobType',
        'projectId',
        'status',
        'type',
      ]);
      expect(JSON.stringify(message)).not.toContain('ml-baseline');
    }

    // Read again with nothing new: nothing posted again.
    const before = reads.count;
    await act(() => queryClient.invalidateQueries({ queryKey: jobKeys.all }));
    expect(reads.count).toBeGreaterThan(before);
    expect(postMessage).toHaveBeenCalledTimes(4);
  });

  it('posts the completion of a job that newer jobs pushed off the first page', async () => {
    const postMessage = framed();
    // Pages of two jobs. First a runs alone; then three newer jobs push it
    // to the second page, where it has completed.
    const newer = ['n1', 'n2', 'n3'].map((id) => job(id, 'running'));
    const lists = {
      before: [job('a', 'running')],
      after: [...newer, job('a', 'completed')],
    };
    let list: Job[] = lists.before;
    const cursors: (string | null)[] = [];
    const handler = http.get(api('/jobs'), ({ request }) => {
      const cursor = new URL(request.url).searchParams.get('cursor');
      cursors.push(cursor);
      const at = Number(cursor ?? 0);
      return HttpResponse.json({
        jobs: list.slice(at, at + 2),
        next_cursor: at + 2 < list.length ? String(at + 2) : '',
      });
    });
    const { queryClient } = renderApp('/projects', [
      capabilities(['https://hub.example.com']),
      handler,
    ]);
    await openProjects();
    await waitFor(() =>
      expect(queryClient.getQueryData(hostBridgeJobsKey)).toBeDefined(),
    );
    expect(postMessage).not.toHaveBeenCalled();

    list = lists.after;
    await act(() => queryClient.invalidateQueries({ queryKey: jobKeys.all }));
    // The first page has no sign of a: the bridge read on until it found it.
    // (A poll may have read the list just before; the last read is this one.)
    expect(cursors.slice(-2)).toEqual([null, '2']);
    await waitFor(() => expect(postMessage).toHaveBeenCalledTimes(1));
    expect(postMessage).toHaveBeenCalledWith(
      {
        type: 'nebi:job-completed',
        jobType: 'install',
        status: 'completed',
        projectId: 'project-a',
      },
      'https://hub.example.com',
    );
  });

  it('never posts to "*", even if the server answered it', async () => {
    const postMessage = framed();
    const { handler, next } = jobLists(
      [job('a', 'running')],
      [job('a', 'completed')],
    );
    const { queryClient } = renderApp('/projects', [
      capabilities(['*', 'https://hub.example.com']),
      handler,
    ]);
    await openProjects();
    await waitFor(() =>
      expect(queryClient.getQueryData(hostBridgeJobsKey)).toBeDefined(),
    );
    next();
    await act(() => queryClient.invalidateQueries({ queryKey: jobKeys.all }));
    await waitFor(() => expect(postMessage).toHaveBeenCalledTimes(1));
    expect(postMessage.mock.calls[0][1]).toBe('https://hub.example.com');
  });

  it('a framed page of a nebi-web without allowed origins reads no job list and posts nothing', async () => {
    const postMessage = framed();
    const { handler, reads } = jobLists([job('a', 'completed')]);
    renderApp('/projects', [capabilities([]), handler]);
    await openProjects();
    // The capabilities were read and said no origin is allowed.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(reads.count).toBe(0);
    expect(postMessage).not.toHaveBeenCalled();
  });

  it('a framed page whose capabilities cannot be read posts nothing', async () => {
    const postMessage = framed();
    const { handler, reads } = jobLists([job('a', 'completed')]);
    renderApp('/projects', [
      http.get(api('/capabilities'), () =>
        refusal(403, 'forbidden_origin', 'not from this page'),
      ),
      handler,
    ]);
    await openProjects();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(reads.count).toBe(0);
    expect(postMessage).not.toHaveBeenCalled();
  });

  it('an unframed page reads no job list and posts nothing', async () => {
    const post = vi.spyOn(window, 'postMessage');
    const { handler, reads } = jobLists(
      [job('a', 'running')],
      [job('a', 'completed')],
    );
    const { queryClient } = renderApp('/projects', [
      capabilities(['https://hub.example.com']),
      handler,
    ]);
    await openProjects();
    await act(() => queryClient.invalidateQueries({ queryKey: jobKeys.all }));
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(reads.count).toBe(0);
    expect(post).not.toHaveBeenCalled();
  });
});
