// The words of the new-version page's job toasts: a version is named by
// versionName() once the job reports the version it recorded (assumption
// 31 of https://github.com/nebari-dev/nebi/issues/740).
import { describe, expect, it } from 'vitest';
import type { Job } from '@/api/types';
import { createVersionMessages } from './hooks';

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
    });
    expect(messages.completed?.(job({ stage: 'install' }))).toEqual({
      title: 'Version created and installed',
      description: 'Ready to use on this machine.',
    });
    expect(messages.failed).toBe('Version couldn’t be created');
  });
});
