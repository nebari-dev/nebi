// What a watched job's toast says when the job ends, and where its action
// goes (src/components/jobs/JobToasts.tsx draws it).
import type { Job, JobType } from '@/api/types';
import { ERROR_TEXT } from '@/lib/errors';
import { jobTypeLabel } from '@/lib/jobs';
import type { JobMessages, JobToastAction } from '@/store/watchedJobs';

/**
 * The job types that make or change a project on this machine or its link:
 * their finished toast opens the project. A publish changes a registry, and
 * delete_files leaves no project to open.
 */
const OPENS_PROJECT: ReadonlySet<JobType> = new Set<JobType>([
  'create',
  'create_version',
  'install',
  'uninstall',
  'registry_import',
  'server_import',
  'push',
  'pull',
  'rebase',
  'reset_to_server',
]);

/** How long an ended toast without an action stays, in ms. */
export const ENDED_TIMEOUT = 5000;

/**
 * The words of an ended job's toast, and the screen's action when it has
 * one, or null when the screen says nothing (see JobMessages: a step that
 * hands its toast on, or a failure shown at a field).
 */
export function endToast(
  job: Job,
  messages: JobMessages | undefined,
): {
  type: 'success' | 'default' | 'error';
  title: string;
  description?: string;
  /** Unset: the default action of endAction. Null: no action. */
  action?: JobToastAction | null;
} | null {
  switch (job.status) {
    case 'completed': {
      const custom = messages?.completed?.(job);
      if (custom === null) return null;
      return {
        type: 'success' as const,
        title: custom?.title ?? `${jobTypeLabel(job.type)} finished`,
        description:
          custom?.description ??
          (job.project_name ? `${job.project_name} is ready.` : undefined),
        ...(custom && custom.action !== undefined
          ? { action: custom.action }
          : {}),
      };
    }
    case 'cancelled': {
      const custom = messages?.cancelled?.(job);
      if (custom) {
        return {
          type: 'default' as const,
          title: custom.title,
          description: custom.description,
          ...(custom.action !== undefined ? { action: custom.action } : {}),
        };
      }
      return {
        type: 'default' as const,
        title: 'Job cancelled',
        description: `${jobTypeLabel(job.type)}${
          job.project_name ? ` on ${job.project_name}` : ''
        }. Nothing changed.`,
      };
    }
    default: {
      const failed =
        typeof messages?.failed === 'function'
          ? messages.failed(job)
          : messages?.failed;
      if (failed === null) return null;
      return {
        type: 'error' as const,
        title: failed ?? `${jobTypeLabel(job.type)} failed`,
        // Only the error map's words: a code it does not know, or no code,
        // leaves the reason to the job's page.
        description:
          (job.error_code && ERROR_TEXT[job.error_code]) || undefined,
      };
    }
  }
}

/**
 * The action of an ended job's toast. "Open project" is left out on the
 * project's own page, where the job's page is the one place left to go.
 */
export function endAction(
  job: Job,
  pathname: string,
): { label: string; to: string } | undefined {
  if (job.status === 'cancelled') return undefined;
  const project = job.project_id;
  if (
    job.status === 'completed' &&
    project &&
    job.type &&
    OPENS_PROJECT.has(job.type) &&
    pathname !== `/projects/${project}` &&
    !pathname.startsWith(`/projects/${project}/`)
  ) {
    return { label: 'Open project', to: `/projects/${project}` };
  }
  return { label: 'View job', to: `/jobs/${job.id}` };
}
