import { describe, expect, it } from 'vitest';
import type { ServerProject } from '@/features/server-import/ImportServerProjectDialog';
import type { PendingImportState } from '@/features/server-import/pending';
import { serverProjectSort, withPendingImport } from './logic';

const project: ServerProject = {
  id: 'sp-ml',
  name: 'ml-baseline',
  local_projects: [{ id: 'local-a', name: 'ml-a' }],
};

const pending = (
  status?: PendingImportState['status'],
): PendingImportState => ({
  localId: 'local-ml',
  name: 'ml-baseline',
  jobId: 'job-import',
  status,
});

const states = (entries: [string, string | undefined][]) => new Map(entries);

describe('withPendingImport', () => {
  it('leaves a row with no import alone', () => {
    expect(withPendingImport(project, undefined, states([]))).toEqual({
      project,
      importing: false,
      settled: false,
    });
  });

  it('is importing while the job runs and the copy is not made yet', () => {
    for (const local of [states([]), states([['local-ml', 'creating']])]) {
      for (const status of [undefined, 'pending', 'running'] as const) {
        expect(withPendingImport(project, pending(status), local)).toEqual({
          project,
          importing: true,
          settled: false,
        });
      }
    }
  });

  it('counts the copy once it is made, while it installs and after', () => {
    for (const [status, state] of [
      ['running', 'installing'],
      ['completed', 'installed'],
      ['failed', 'install_failed'],
    ] as const) {
      const row = withPendingImport(
        project,
        pending(status),
        states([['local-ml', state]]),
      );
      expect(row.importing).toBe(false);
      expect(row.settled).toBe(false);
      expect(row.project.local_projects).toEqual([
        { id: 'local-a', name: 'ml-a' },
        { id: 'local-ml', name: 'ml-baseline' },
      ]);
    }
  });

  it('counts the copy of a completed import this window has not listed yet', () => {
    const row = withPendingImport(project, pending('completed'), states([]));
    expect(row.project.local_projects).toHaveLength(2);
    expect(row.settled).toBe(false);
  });

  it('is settled once the server’s list names the copy', () => {
    const listed = {
      ...project,
      local_projects: [
        ...(project.local_projects ?? []),
        { id: 'local-ml', name: 'ml-baseline' },
      ],
    };
    expect(withPendingImport(listed, pending('running'), states([]))).toEqual({
      project: listed,
      importing: false,
      settled: true,
    });
  });

  it('is settled when the import failed and left nothing', () => {
    for (const status of ['failed', 'cancelled'] as const) {
      expect(withPendingImport(project, pending(status), states([]))).toEqual({
        project,
        importing: false,
        settled: true,
      });
    }
  });
});

describe('serverProjectSort', () => {
  it('asks for the name or the push time, most recent first when ascending', () => {
    expect(serverProjectSort({ column: 'name', direction: 'asc' })).toBe(
      'name_asc',
    );
    expect(serverProjectSort({ column: 'name', direction: 'desc' })).toBe(
      'name_desc',
    );
    expect(serverProjectSort({ column: 'latest', direction: 'asc' })).toBe(
      'pushed_newest',
    );
    expect(serverProjectSort({ column: 'latest', direction: 'desc' })).toBe(
      'pushed_oldest',
    );
  });
});
