import { afterEach, describe, expect, it, vi } from 'vitest';
import type { Job } from '@/api/types';
import {
  completionTracker,
  isFramed,
  JOB_COMPLETED,
  jobCompletedMessage,
  postToHost,
  targetOrigins,
} from './hostBridge';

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
  stage: 'install',
  error: 'a log line',
  version_id: 'f'.repeat(64),
});

/** Makes the window look framed, with parent as its parent. */
function framedBy(parent: { postMessage: (...args: unknown[]) => void }) {
  vi.spyOn(window, 'parent', 'get').mockReturnValue(
    parent as unknown as Window,
  );
}

afterEach(() => vi.restoreAllMocks());

describe('isFramed', () => {
  it('is false for a top-level window and true for a framed one', () => {
    expect(isFramed()).toBe(false);
    framedBy({ postMessage: vi.fn() });
    expect(isFramed()).toBe(true);
  });
});

describe('targetOrigins', () => {
  it('keeps each http or https origin once, as a browser writes it', () => {
    expect(
      targetOrigins([
        'https://hub.example.com',
        'http://localhost:8888',
        'https://hub.example.com',
        'http://[::1]:9000',
      ]),
    ).toEqual([
      'https://hub.example.com',
      'http://localhost:8888',
      'http://[::1]:9000',
    ]);
  });

  it('drops "*" and anything that is not an origin, so nothing is posted to an unnamed target', () => {
    expect(
      targetOrigins([
        '*',
        '/',
        'null',
        '',
        'https://hub.example.com/',
        'https://hub.example.com/user/alice',
        'https://HUB.example.com',
        'https://hub.example.com:443',
        'https://alice@hub.example.com',
        'file:///etc',
        'javascript:alert(1)',
        'hub.example.com',
      ]),
    ).toEqual([]);
    expect(targetOrigins(undefined)).toEqual([]);
    expect(targetOrigins(null)).toEqual([]);
    expect(targetOrigins([])).toEqual([]);
  });
});

describe('jobCompletedMessage', () => {
  it('carries the type, the job type, the status and the project ID, and nothing else', () => {
    expect(jobCompletedMessage(job('1', 'completed', 'create'))).toStrictEqual({
      type: 'nebi:job-completed',
      jobType: 'create',
      status: 'completed',
      projectId: 'project-1',
    });
    expect(JOB_COMPLETED).toBe('nebi:job-completed');
  });
});

describe('postToHost', () => {
  const message = jobCompletedMessage(job('1', 'completed'));

  it('posts to the parent once per named origin', () => {
    const parent = { postMessage: vi.fn() };
    framedBy(parent);
    postToHost(message, ['https://hub.example.com', 'http://localhost:8888']);
    expect(parent.postMessage.mock.calls).toEqual([
      [message, 'https://hub.example.com'],
      [message, 'http://localhost:8888'],
    ]);
  });

  it('never posts to "*"', () => {
    const parent = { postMessage: vi.fn() };
    framedBy(parent);
    postToHost(message, ['*']);
    expect(parent.postMessage).not.toHaveBeenCalled();
  });

  it('posts nothing when the page is not framed', () => {
    const post = vi.spyOn(window, 'postMessage');
    postToHost(message, ['https://hub.example.com']);
    expect(post).not.toHaveBeenCalled();
  });
});

describe('completionTracker', () => {
  it('takes the first list as the baseline and then reports each job that completed since the last list', () => {
    const completed = completionTracker();
    expect(completed([job('a', 'running'), job('old', 'completed')])).toEqual(
      [],
    );
    // a completes, b started and completed between two reads, c is new and
    // running, old stays completed.
    expect(
      completed([
        job('c', 'running'),
        job('b', 'completed'),
        job('a', 'completed'),
        job('old', 'completed'),
      ]).map((j) => j.id),
    ).toEqual(['b', 'a']);
    // Nothing new: nothing reported again.
    expect(
      completed([
        job('c', 'running'),
        job('b', 'completed'),
        job('a', 'completed'),
      ]),
    ).toEqual([]);
    expect(
      completed([job('c', 'completed'), job('b', 'completed')]).map(
        (j) => j.id,
      ),
    ).toEqual(['c']);
  });

  it('does not report a job that failed or was cancelled', () => {
    const completed = completionTracker();
    completed([job('a', 'running'), job('b', 'pending')]);
    expect(
      completed([
        job('a', 'failed'),
        job('b', 'cancelled'),
        job('c', 'failed'),
      ]),
    ).toEqual([]);
  });
});
