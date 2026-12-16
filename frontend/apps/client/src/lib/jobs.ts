// What the app knows about each job type: its name, the words while it
// runs, and the ONE table of what a finished job of that type makes stale.
// useStartJob invalidates these keys when a watched job ends; a page that
// shows a job's effect needs no refetch of its own.

import type { QueryKey } from '@tanstack/react-query';
import type { Job, JobType } from '@/api/types';
import { accessKeys } from '@/hooks/useAccess';
import { jobKeys } from '@/hooks/useJobs';
import { projectKeys } from '@/hooks/useProjects';
import { publicationKeys } from '@/hooks/usePublications';
import { serverProjectKeys } from '@/hooks/useServerProjects';
import { syncKeys } from '@/hooks/useSync';
import { versionKeys } from '@/hooks/useVersions';
import type { JobMessages } from '@/store/watchedJobs';

/** The name of each job type, as the Jobs page's "By" column has it. */
export const JOB_TYPE_LABELS: Record<JobType, string> = {
  create: 'Create project',
  create_version: 'Create version',
  install: 'Install',
  uninstall: 'Uninstall',
  delete_files: 'Delete files',
  publish: 'Publish',
  unpublish: 'Unpublish',
  registry_import: 'Import from registry',
  server_import: 'Import from server',
  push: 'Push',
  pull: 'Pull',
  rebase: 'Keep my versions',
  reset_to_server: 'Use the server’s versions',
};

const RUNNING_VERBS: Record<JobType, string> = {
  create: 'Creating',
  create_version: 'Creating a version of',
  install: 'Installing',
  uninstall: 'Uninstalling',
  delete_files: 'Deleting',
  publish: 'Publishing',
  unpublish: 'Unpublishing from',
  registry_import: 'Importing',
  server_import: 'Importing',
  push: 'Pushing',
  pull: 'Pulling',
  rebase: 'Updating your versions of',
  reset_to_server: 'Deleting your versions of',
};

/** The words while a job runs: "Installing ml-baseline…". */
export function runningTitle(job: Pick<Job, 'type' | 'project_name'>): string {
  const verb = job.type ? RUNNING_VERBS[job.type] : 'Running';
  return job.project_name ? `${verb} ${job.project_name}…` : `${verb}…`;
}

/** The type's name, or "Job" for a type this app does not know. */
export function jobTypeLabel(type: string | undefined | null): string {
  return (type && JOB_TYPE_LABELS[type as JobType]) || 'Job';
}

const projectAndVersions = (job: Job): QueryKey[] => [
  projectKeys.all,
  ...(job.project_id ? [versionKeys.project(job.project_id)] : []),
];
const withSync = (job: Job): QueryKey[] => [
  ...projectAndVersions(job),
  ...(job.project_id ? [syncKeys.project(job.project_id)] : []),
  serverProjectKeys.all,
];
const withPublications = (job: Job): QueryKey[] => [
  ...projectAndVersions(job),
  ...(job.project_id ? [publicationKeys.project(job.project_id)] : []),
];

/**
 * What a finished job of each type makes stale. The job lists are stale
 * after every job and are not repeated here.
 */
const JOB_INVALIDATIONS: Record<JobType, (job: Job) => QueryKey[]> = {
  create: projectAndVersions,
  create_version: projectAndVersions,
  install: projectAndVersions,
  uninstall: projectAndVersions,
  delete_files: () => [projectKeys.all, versionKeys.all, syncKeys.all],
  publish: withPublications,
  unpublish: withPublications,
  registry_import: projectAndVersions,
  server_import: (job) => [...withSync(job), accessKeys.all],
  push: (job) => [...withSync(job), accessKeys.all],
  pull: withSync,
  rebase: (job) => [...withSync(job), ...withPublications(job)],
  reset_to_server: (job) => [...withSync(job), ...withPublications(job)],
};

/** The keys a finished job makes stale, the job lists included. */
export function keysToInvalidate(job: Job): QueryKey[] {
  const forType = job.type ? JOB_INVALIDATIONS[job.type] : undefined;
  return [jobKeys.all, ...(forType ? forType(job) : [projectKeys.all])];
}

/**
 * The cancelled toast of an import (from a registry or a server). A cancel
 * before the import commits undoes it, so the default "Nothing changed" is
 * true. After it commits the job reports the version it imported, and the
 * project stays: a cancel during the install leaves it imported but not
 * installed (internal/client/sdk/local/import.go, importJob).
 */
export function importCancelled(
  name: string,
): NonNullable<JobMessages['cancelled']> {
  return (job) => {
    if (!job.version_id || !job.project_id) return undefined;
    const install = !!job.install;
    const to = `/projects/${job.project_id}`;
    return {
      title: install ? 'Installation cancelled' : `${name} imported`,
      description: install
        ? `${name} was imported, but its environment wasn’t installed.`
        : undefined,
      action: {
        label: 'Open project',
        onClick: ({ navigate }) => navigate(to),
      },
    };
  };
}
