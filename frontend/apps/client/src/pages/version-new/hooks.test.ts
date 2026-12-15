// The words of the new-version page's job toasts: a version is named by
// versionName() once the job reports the version it recorded (assumption
// 31 of https://github.com/nebari-dev/nebi/issues/740).
import { describe, expect, it, vi } from 'vitest';
import type { Job } from '@/api/types';
import { useProjectPageState } from '../project-detail/store';
import { canPushNow, createVersionMessages } from './hooks';

const source = {
  id: `b6a9d13${'0'.repeat(57)}`,
  description: 'Swapped tensorflow for scikit-learn',
};
const recorded = `79395e2${'1'.repeat(57)}`;
const job = (fields: Partial<Job>): Job => ({
  id: 'job-1',
  type: 'create_version',
  status: 'completed',
  project_id: 'p-1',
  project_name: 'Project_1',
  ...fields,
});

describe('createVersionMessages', () => {
  const messages = createVersionMessages(
    'Pinned pandas for the report',
    source,
  );

  it('keeps the default running words: the version has no ID yet', () => {
    expect(messages.running).toBeUndefined();
  });

  it('names the new version and the one it started from, as the prototype’s toast does', () => {
    expect(
      messages.completed?.(job({ stage: 'lock', version_id: recorded })),
    ).toEqual({
      title: 'Version created',
      description:
        '“Pinned pandas for the report” (79395e2), from “Swapped tensorflow for scikit-learn” (b6a9d13)',
      // No action: c17 has Push to server only when the push can go.
      action: null,
    });
  });

  it('names the new version when it was also installed', () => {
    expect(
      messages.completed?.(job({ stage: 'install', version_id: recorded })),
    ).toEqual({
      title: 'Version created and installed',
      description:
        '“Pinned pandas for the report” (79395e2). Ready to use on this machine.',
    });
  });

  it('names no version when the job reported none', () => {
    expect(messages.completed?.(job({ stage: 'lock' }))).toEqual({
      title: 'Version created',
      description: undefined,
      action: null,
    });
    expect(messages.completed?.(job({ stage: 'install' }))).toEqual({
      title: 'Version created and installed',
      description: 'Ready to use on this machine.',
    });
    expect(messages.failed).toBe('Version couldn’t be created');
  });
});

describe('the end of a create_version job on the project page', () => {
  it('offers Push to server when the push can go now (c17), which opens the version and asks the page to push', () => {
    const messages = createVersionMessages('Pinned pandas', source, {
      projectId: 'p-1',
      canPush: () => true,
    });
    const words = messages.completed?.(
      job({ stage: 'lock', version_id: recorded }),
    );
    expect(words?.action?.label).toBe('Push to server');
    const navigate = vi.fn();
    words?.action?.onClick({ navigate });
    expect(navigate).toHaveBeenCalledWith(`/projects/p-1/versions/${recorded}`);
    expect(useProjectPageState.getState().pushRequest).toEqual({
      projectId: 'p-1',
      versionId: recorded,
    });
  });

  it('offers nothing when the push can’t go, and keeps the default after an install', () => {
    const messages = createVersionMessages('Pinned pandas', source, {
      projectId: 'p-1',
      canPush: () => false,
    });
    expect(
      messages.completed?.(job({ stage: 'lock', version_id: recorded }))
        ?.action,
    ).toBeNull();
    expect(
      messages.completed?.(job({ stage: 'install', version_id: recorded })),
    ).not.toHaveProperty('action');
  });

  it('selects the new version on the project page the form left for', () => {
    const messages = createVersionMessages('Pinned pandas', source, {
      projectId: 'p-1',
      canPush: () => false,
    });
    const navigate = vi.fn();
    messages.onCompleted?.(job({ version_id: recorded }), {
      pathname: '/projects/p-1',
      navigate,
    });
    expect(navigate).toHaveBeenCalledWith(`/projects/p-1/versions/${recorded}`);
    navigate.mockClear();
    messages.onCompleted?.(job({ version_id: recorded }), {
      pathname: `/projects/p-1/versions/${source.id}`,
      navigate,
    });
    expect(navigate).not.toHaveBeenCalled();
  });
});

describe('canPushNow', () => {
  const linked = { server_links: [{ id: 'l-1', active: true }] };
  const connected = { connection: { url: 'https://nebi.example.com' } };
  it('needs a link, a reachable signed-in server and a server project', () => {
    expect(canPushNow(linked, connected)).toBe(true);
    expect(canPushNow({ server_links: [] }, connected)).toBe(false);
    expect(canPushNow(linked, {})).toBe(false);
    expect(
      canPushNow(linked, {
        connection: { ...connected.connection, auth_expired: true },
      }),
    ).toBe(false);
    expect(
      canPushNow(linked, {
        connection: {
          ...connected.connection,
          unreachable_since: '2026-12-15T00:00:00Z',
        },
      }),
    ).toBe(false);
    expect(canPushNow(linked, connected, { state: 'gone' })).toBe(false);
    expect(canPushNow(linked, connected, { state: 'denied' })).toBe(false);
  });
});
