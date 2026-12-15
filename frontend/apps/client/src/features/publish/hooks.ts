// The publish feature's reads and writes, on the shared API module and key
// factory (src/api/publications.ts, src/hooks/usePublications.ts).
//
// A Save of the publish dialog can need several jobs: one publish of every
// new target, and one unpublish per registry switched off. The client API
// refuses a job for a project while another of its jobs is pending or
// running (project_busy), so the steps run one after another: each starts
// when the job before it has ended. The window watches every job as any
// other (useWatchedJobs: the toast, Cancel, the invalidation), and the next
// step waits on that same watched job's query; nothing here polls a job.

import { toast } from '@nebi/ui/components/ui/toast';
import { versionName } from '@nebi/ui/lib/version-name';
import {
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { type PublicationList, publicationsApi } from '@/api/publications';
import type { Job, Version } from '@/api/types';
import { jobKeys } from '@/hooks/useJobs';
import { publicationKeys } from '@/hooks/usePublications';
import { versionKeys } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { isActiveStatus, pollFasterWhile } from '@/lib/polling';
import { type JobMessages, useWatchedJobs } from '@/store/watchedJobs';
import {
  hostsOf,
  type Publication,
  type PublishPlan,
  type PublishRow,
  type PublishTarget,
  publicationsOf,
  referenceOf,
} from './plan';
import { useVersionSummary } from './useVersionSummary';

const changing = (p: Publication) =>
  p.status === 'publishing' || p.status === 'unpublishing';

/**
 * GET /projects/{id}/publications, polled while one of them is being
 * published or unpublished (by this window, the CLI or another window).
 */
export function useProjectPublications(projectId: string) {
  return useQuery({
    queryKey: publicationKeys.project(projectId),
    queryFn: ({ signal }) => publicationsApi.list(projectId, signal),
    enabled: projectId !== '',
    refetchInterval: pollFasterWhile<PublicationList>(
      (data) => data?.publications?.some(changing) ?? false,
    ),
  });
}

/** The publications of one version, read from its project's list. */
export function useVersionPublications(projectId: string, versionId: string) {
  const query = useProjectPublications(projectId);
  return {
    ...query,
    publications: publicationsOf(query.data?.publications, versionId),
  };
}

/** The version's name in a toast: “Added seaborn” (4a2e9f1). */
function nameOf(version: Pick<Version, 'id' | 'description'>): string {
  return versionName({
    id: version.id ?? '',
    description: version.description,
  });
}

export function publishMessages(
  version: Pick<Version, 'id' | 'description'>,
  hosts: string,
): JobMessages {
  return {
    running: `Publishing to ${hosts}…`,
    completed: () => ({
      title: `Published to ${hosts}`,
      description: nameOf(version),
    }),
    failed: `Couldn’t publish to ${hosts}`,
  };
}

export function unpublishMessages(
  version: Pick<Version, 'id' | 'description'>,
  host: string,
): JobMessages {
  return {
    running: `Unpublishing from ${host}…`,
    completed: () => ({
      title: `Unpublished from ${host}`,
      description: nameOf(version),
    }),
    failed: `Couldn’t unpublish from ${host}`,
  };
}

/** A refusal of one step of a Save, with the row it is about when known. */
export class PublishStepError extends Error {
  readonly rowKey?: string;
  readonly cause: unknown;
  constructor(cause: unknown, rowKey?: string) {
    super(cause instanceof Error ? cause.message : String(cause));
    this.name = 'PublishStepError';
    this.cause = cause;
    this.rowKey = rowKey;
  }
}

/** Resolves when the watched job's query reports it ended. */
export function whenJobEnds(queryClient: QueryClient, id: string) {
  return new Promise<Job>((resolve) => {
    const ended = () => {
      const job = queryClient.getQueryData<Job>(jobKeys.detail(id));
      return job && !isActiveStatus(job.status) ? job : undefined;
    };
    const now = ended();
    if (now) {
      resolve(now);
      return;
    }
    const unsubscribe = queryClient.getQueryCache().subscribe(() => {
      const job = ended();
      if (!job) return;
      unsubscribe();
      resolve(job);
    });
  });
}

type Step =
  | { kind: 'publish'; targets: PublishTarget[]; rows: PublishRow[] }
  | { kind: 'unpublish' | 'forget'; row: PublishRow; publication: Publication };

function stepsOf(plan: PublishPlan): Step[] {
  const steps: Step[] = [];
  if (plan.publish.length > 0) {
    steps.push({
      kind: 'publish',
      targets: plan.publish.map((p) => p.target),
      rows: plan.publish.map((p) => p.row),
    });
  }
  for (const { row, publication } of plan.remove) {
    steps.push({ kind: row.off, row, publication });
  }
  return steps;
}

interface SaveInput {
  version: Pick<Version, 'id' | 'description'>;
  plan: PublishPlan;
}

/**
 * Saves the publish dialog. It resolves once the first step has started,
 * so the dialog can show a refusal of it at its row, and runs the rest in
 * the background: a refusal there is an error toast.
 */
export function useSavePublishChanges(projectId: string) {
  const queryClient = useQueryClient();
  const watch = useWatchedJobs((s) => s.watch);

  const runStep = async (step: Step, input: SaveInput) => {
    const versionId = input.version.id ?? '';
    switch (step.kind) {
      case 'publish': {
        try {
          const { job } = await publicationsApi.publish(projectId, versionId, {
            targets: step.targets,
          });
          if (job?.id)
            watch(job, publishMessages(input.version, hostsOf(step.rows)));
          return job;
        } catch (error) {
          const index = (error as { details?: { target?: unknown } }).details
            ?.target;
          const row = typeof index === 'number' ? step.rows[index] : undefined;
          throw new PublishStepError(error, row?.key);
        }
      }
      case 'unpublish': {
        try {
          const { job } = await publicationsApi.unpublish(
            step.publication.id ?? '',
          );
          if (job?.id)
            watch(job, unpublishMessages(input.version, step.row.host));
          return job;
        } catch (error) {
          throw new PublishStepError(error, step.row.key);
        }
      }
      case 'forget': {
        try {
          await publicationsApi.forget(step.publication.id ?? '');
        } catch (error) {
          throw new PublishStepError(error, step.row.key);
        }
        await Promise.all([
          queryClient.invalidateQueries({
            queryKey: publicationKeys.project(projectId),
          }),
          queryClient.invalidateQueries({
            queryKey: versionKeys.project(projectId),
          }),
        ]);
        toast.add({
          type: 'success',
          title: `Forgotten in ${step.row.host}`,
          description: `${referenceOf(step.publication)} stays in the registry. Nebi no longer lists it.`,
        });
        return null;
      }
    }
  };

  const runRest = async (
    rest: Step[],
    after: Job | null | undefined,
    input: SaveInput,
  ) => {
    let last = after;
    for (const step of rest) {
      if (last?.id) {
        const ended = await whenJobEnds(queryClient, last.id);
        if (ended.status === 'cancelled') return;
      }
      try {
        last = await runStep(step, input);
      } catch (error) {
        const cause = error instanceof PublishStepError ? error.cause : error;
        const host =
          step.kind === 'publish' ? hostsOf(step.rows) : step.row.host;
        toast.add({
          type: 'error',
          title:
            step.kind === 'publish'
              ? `Couldn’t publish to ${host}`
              : `Couldn’t unpublish from ${host}`,
          description: errorText(cause),
        });
        last = null;
      }
    }
  };

  return useMutation({
    mutationFn: async (input: SaveInput) => {
      const [first, ...rest] = stepsOf(input.plan);
      if (!first) return;
      const job = await runStep(first, input);
      if (rest.length > 0) void runRest(rest, job, input);
    },
  });
}

/**
 * Publishes the version again to the registries whose last publish failed,
 * under the references they have: "Try again" of the results banner.
 */
export function useRetryPublish(projectId: string) {
  const watch = useWatchedJobs((s) => s.watch);
  return useMutation({
    mutationFn: async ({
      version,
      publications,
    }: {
      version: Pick<Version, 'id' | 'description'>;
      publications: Publication[];
    }) => {
      const { job } = await publicationsApi.publish(
        projectId,
        version.id ?? '',
        {
          targets: publications.map((p) => ({
            registry_id: p.registry_id ?? '',
            repository: p.repository ?? '',
            tag: p.tag ?? '',
          })),
        },
      );
      if (job?.id) {
        watch(
          job,
          publishMessages(
            version,
            hostsOf(publications.map((p) => ({ host: p.host ?? '' }))),
          ),
        );
      }
      return job;
    },
  });
}

/** The references a version is published under: here, then the server's. */
export function usePublishedReferences({
  projectId,
  versionId,
}: {
  projectId: string;
  versionId: string;
}) {
  const { version } = useVersionSummary(projectId, versionId);
  const { publications } = useVersionPublications(
    projectId,
    version?.id ?? versionId,
  );
  const refs = new Set<string>();
  for (const p of publications) {
    if (p.status === 'published' || p.status === 'unpublishing') {
      refs.add(referenceOf(p));
    }
  }
  for (const p of version?.server_publications ?? []) refs.add(referenceOf(p));
  return [...refs];
}
