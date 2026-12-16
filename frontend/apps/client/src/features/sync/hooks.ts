// What a click on a sync control does, built on the shared API modules
// and the one job hook (useStartJob): the push and its check, the pull and
// the refresh before it, "Keep mine" (rebase, then a push when Push to
// server asked for it) and "Use the server's" (reset to the server, after
// an uninstall when an unpushed version is installed). A dialog that asks
// first reads the push check or the sync state and sends back what it
// showed (assumption 34 of https://github.com/nebari-dev/nebi/issues/740).
//
// Each job's toast says what this click is about ("Version pushed",
// "2 new versions pulled"), from what the page knew when it started: the
// words are kept per job, as useStartJob takes one set of messages per
// hook.
import { toast } from '@nebi/ui/components/ui/toast';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useMemo, useRef } from 'react';
import { projectsApi } from '@/api/projects';
import {
  type ProjectSync,
  type PullRequest,
  type PushRequest,
  type ResetToServerRequest,
  syncApi,
} from '@/api/sync';
import type { Job, Version } from '@/api/types';
import { projectKeys, useProject } from '@/hooks/useProjects';
import { useStartJob } from '@/hooks/useStartJob';
import { syncKeys } from '@/hooks/useSync';
import { useVersions, versionKeys } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { jobTypeLabel } from '@/lib/jobs';
import type { JobMessages } from '@/store/watchedJobs';
import {
  type MissingVersion,
  type SyncDialog,
  type TagSync,
  useSyncState,
} from './store';
import {
  versions as nVersions,
  pulledToast,
  pushedAfterRebaseToast,
  pushedToast,
  pushResult,
  seen,
  yourVersions,
  yourVersionsAre,
} from './words';

/** What a sync job's toast says, kept for the job it was started for. */
interface Words {
  running?: string;
  description?: string;
  /** The toast of the action this job is a step of (JobMessages.toastId). */
  toastId?: string;
  completed?: (job: Job) => { title: string; description?: string } | null;
  /** The failed title, or null when the screen shows the failure itself. */
  failed?: (job: Job) => string | null;
}

const wordsByJob = new Map<string, Words>();

type JobAnswer = { job?: Job | null } | null | undefined;

/**
 * useStartJob with words given per call: the running title is read as
 * the toast appears, right after the start, and the end by the job's ID.
 */
function useSyncJob<TInput>(
  start: (input: TInput) => Promise<JobAnswer>,
  failed: string,
) {
  const next = useRef<Words>({});
  const messages = useMemo<JobMessages>(
    () => ({
      get running() {
        return next.current.running;
      },
      get description() {
        return next.current.description;
      },
      get toastId() {
        return next.current.toastId;
      },
      completed: (job: Job) => {
        const words = job.id ? wordsByJob.get(job.id) : undefined;
        if (words?.completed) return words.completed(job);
        return { title: `${jobTypeLabel(job.type)} finished` };
      },
      failed: (job: Job) => {
        const words = job.id ? wordsByJob.get(job.id) : undefined;
        return words?.failed ? words.failed(job) : failed;
      },
    }),
    [failed],
  );
  return useStartJob(
    async ({ input, words }: { input: TInput; words: Words }) => {
      next.current = words;
      const answer = await start(input);
      if (answer?.job?.id) wordsByJob.set(answer.job.id, words);
      return answer;
    },
    messages,
  );
}

/** Whether a version is here only. */
export function isUnpushed(v: Pick<Version, 'sync_state'>): boolean {
  return v.sync_state === 'ready_to_push' || v.sync_state === 'needs_rebase';
}

/** The running toast's text of "Use the server's" over an installed version. */
const UNINSTALLED_FIRST = 'The installed version is uninstalled first.';

function errorToast(title: string, error: unknown) {
  toast.add({ type: 'error', title, description: errorText(error) });
}

/** The sync actions of a project's page. */
export function useSyncActions(projectId: string) {
  const queryClient = useQueryClient();
  const project = useProject(projectId).data;
  const versionList = useVersions(projectId).data?.versions;
  const all = useMemo(
    () =>
      (versionList ?? []).filter((v): v is Version & { id: string } => !!v.id),
    [versionList],
  );
  const openDialog = useSyncState((s) => s.openDialog);
  const closeDialog = useSyncState((s) => s.closeDialog);
  const setStep = useSyncState((s) => s.setStep);
  const serverName =
    project?.server_links?.find((l) => l.active)?.server_project_name ??
    project?.name ??
    '';

  const check = useMutation({
    mutationFn: (body: PushRequest) => syncApi.checkPush(projectId, body),
  });
  // A refresh reads the server's line: the versions on the server only,
  // the project's state and its link's status may all change.
  const refresh = useMutation({
    mutationFn: () => syncApi.refresh(projectId),
    onSuccess: (sync) =>
      queryClient.setQueryData(syncKeys.project(projectId), sync),
    onSettled: (_data, error) =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: versionKeys.project(projectId),
        }),
        queryClient.invalidateQueries({ queryKey: projectKeys.all }),
        ...(error
          ? [
              queryClient.invalidateQueries({
                queryKey: syncKeys.project(projectId),
              }),
            ]
          : []),
      ]),
  });
  const pushJob = useSyncJob(
    (body: PushRequest) => syncApi.push(projectId, body),
    'Couldn’t push',
  );
  const pullJob = useSyncJob(
    (body: PullRequest) => syncApi.pull(projectId, body),
    'Couldn’t pull',
  );
  const rebaseJob = useSyncJob(
    (_: undefined) => syncApi.rebase(projectId),
    'Couldn’t update your versions',
  );
  const resetJob = useSyncJob(
    (body: ResetToServerRequest) => syncApi.resetToServer(projectId, body),
    'Couldn’t use the server’s versions',
  );
  const uninstallJob = useSyncJob(
    (_: undefined) => projectsApi.uninstall(projectId),
    'Version couldn’t uninstall',
  );

  const byId = new Map(all.map((v) => [v.id, v]));
  const unpushed = all.filter(isUnpushed);

  /** The unpushed versions newer than versionId: what a push of it leaves here. */
  const leftAfter = (versionId: string) => {
    const at = all.findIndex((v) => v.id === versionId);
    const target = byId.get(versionId);
    if (!target || !isUnpushed(target)) return unpushed.length;
    return all.slice(0, at).filter(isUnpushed).length;
  };

  /** Pushes a version (and the unpushed ones it is based on), watched. */
  const push = (
    versionId: string,
    options: { serverName?: string; overwrite?: TagSync[] } = {},
  ) => {
    const left = leftAfter(versionId);
    const names = new Map(byId);
    const name = options.serverName ?? serverName;
    return pushJob.mutateAsync(
      {
        input: {
          version_id: versionId || undefined,
          server_name: options.serverName,
          overwrite_tags_seen: options.overwrite?.length
            ? seen(options.overwrite)
            : undefined,
        },
        words: {
          completed: (job) =>
            pushedToast(pushResult(job), {
              serverName: name,
              byId: names,
              left,
            }),
          // A first push whose name is taken asks again in its dialog,
          // with the error at the field (assumption 21 of
          // https://github.com/nebari-dev/nebi/issues/740): no toast.
          failed: (job) =>
            options.serverName && job.error_code === 'server_name_taken'
              ? null
              : 'Couldn’t push',
        },
      },
      {
        onSuccess: (answer) => {
          const jobId = answer?.job?.id;
          if (jobId) {
            setStep(projectId, {
              kind: 'push',
              jobId,
              versionId,
              serverName: options.serverName,
            });
          }
        },
      },
    );
  };

  /**
   * Push to server: checks first, then asks when the push needs a choice
   * (a first push, new versions on the server, a tag that changed on both
   * sides), else pushes.
   */
  const requestPush = async (versionId: string) => {
    let answer: Awaited<ReturnType<typeof syncApi.checkPush>>;
    try {
      answer = await check.mutateAsync({ version_id: versionId || undefined });
    } catch (error) {
      errorToast('Couldn’t push', error);
      return;
    }
    if (answer.creates_project) {
      openDialog(projectId, {
        kind: 'first-push',
        versionId,
        name: project?.name,
      });
    } else if (answer.missing?.length) {
      openDialog(projectId, {
        kind: 'versions',
        push: { versionId },
        missing: answer.missing,
      });
    } else if (answer.tag_conflicts?.length) {
      openDialog(projectId, {
        kind: 'tags',
        mode: 'push',
        versionId,
        tags: answer.tag_conflicts,
      });
    } else {
      push(versionId).catch((error) => errorToast('Couldn’t push', error));
    }
  };

  /**
   * Pulls the server's versions; resetTags puts back the tags the user
   * agreed to. The toast says what the job brought, naming its versions
   * from the server's versions read before (missing) and this machine's.
   */
  const pull = (missing: MissingVersion[], resetTags: TagSync[] = []) => {
    const names = new Map(byId);
    for (const m of missing) {
      if (m.id) names.set(m.id, { ...m, id: m.id });
    }
    return pullJob
      .mutateAsync({
        input: resetTags.length ? { reset_tags_seen: seen(resetTags) } : {},
        words: {
          completed: (job) => pulledToast(job.result?.pull, names),
        },
      })
      .catch((error) => errorToast('Couldn’t pull', error));
  };

  /**
   * Pull: reads the server first, so the toast says what came; a tag that
   * changed here and on the server asks first, with "Use the server's"
   * selected.
   */
  const requestPull = async () => {
    let sync: Awaited<ReturnType<typeof syncApi.refresh>>;
    try {
      sync = await refresh.mutateAsync();
    } catch (error) {
      errorToast('Couldn’t pull', error);
      return;
    }
    const conflicts = (sync.tags ?? []).filter((t) => t.state === 'conflict');
    if (sync.state === 'diverged') {
      openDialog(projectId, { kind: 'versions', missing: sync.missing ?? [] });
    } else if (conflicts.length) {
      openDialog(projectId, { kind: 'tags', mode: 'pull', tags: conflicts });
    } else {
      void pull(sync.missing ?? []);
    }
  };

  /** What the last read of the sync state says the server has that this machine lacks. */
  const knownMissing = () =>
    queryClient.getQueryData<ProjectSync>(syncKeys.project(projectId))
      ?.missing ?? [];

  /** "Use the server's tags": a pull that puts back the tags shown. */
  const pullResettingTags = (tags: TagSync[]) => pull(knownMissing(), tags);

  /** "Keep mine" after Pull: the versions are pulled, the tags left alone. */
  const requestPullKeepingTags = () => pull(knownMissing());

  /** "Keep mine": a rebase, then the push Push to server asked for. */
  const keepMine = (pushVersionId?: string) => {
    const count = unpushed.length;
    const left = pushVersionId ? leftAfter(pushVersionId) : count;
    return rebaseJob
      .mutateAsync(
        {
          input: undefined,
          words: pushVersionId
            ? {
                running: `Preparing ${nVersions(count)} to push…`,
                completed: () => ({
                  title: `${yourVersionsAre(count)} the latest`,
                  description: 'Then they’re pushed.',
                }),
              }
            : {
                running: `Updating ${yourVersions(count)}…`,
                completed: () => ({
                  title: `${yourVersionsAre(count)} the latest`,
                  description: 'Push when you’re ready.',
                }),
              },
        },
        {
          onSuccess: (answer) => {
            const jobId = answer?.job?.id;
            if (jobId) {
              setStep(projectId, {
                kind: 'rebase',
                jobId,
                thenPush: pushVersionId,
                count,
                left,
              });
            }
          },
        },
      )
      .catch((error) => errorToast('Couldn’t update your versions', error));
  };

  /**
   * The push after "Keep mine and push", of the rebased version: count
   * versions move, and left of them stay here, as before the rebase.
   */
  const pushRebased = (newId: string, count: number, left: number) => {
    const pushed = Math.max(count - left, 1);
    return pushJob
      .mutateAsync(
        {
          input: { version_id: newId },
          words: {
            running: `Pushing ${nVersions(pushed)}…`,
            completed: () => pushedAfterRebaseToast(pushed, left),
          },
        },
        {
          onSuccess: (answer) => {
            const jobId = answer?.job?.id;
            if (jobId) {
              setStep(projectId, { kind: 'push', jobId, versionId: newId });
            }
          },
        },
      )
      .catch((error) => errorToast('Couldn’t push', error));
  };

  /**
   * The reset itself: deletes exactly the unpushed versions shown. After
   * an uninstall it carries on in the uninstall's toast (toastId).
   */
  const reset = (ids: string[], uninstalled: boolean, toastId?: string) => {
    const n = ids.length;
    return resetJob
      .mutateAsync(
        {
          input: { unpushed_version_ids: ids },
          words: {
            running: `Deleting ${yourVersions(n)}…`,
            description: uninstalled ? UNINSTALLED_FIRST : undefined,
            toastId,
            completed: () => ({
              title: n === 1 ? 'Version deleted' : `${n} versions deleted`,
              description: uninstalled
                ? 'Nothing is installed for this project.'
                : 'Your list matches the server.',
            }),
          },
        },
        {
          onSuccess: (answer) => {
            const jobId = answer?.job?.id;
            if (jobId) {
              setStep(projectId, { kind: 'reset', jobId, unpushed: ids });
            }
          },
        },
      )
      .catch((error) => {
        // The uninstall's running toast would wait for a job that never came.
        if (toastId) toast.close(toastId);
        errorToast('Couldn’t use the server’s versions', error);
      });
  };

  /**
   * "Use the server's": deletes the unpushed versions shown and pulls the
   * server's. An installed one is uninstalled first: the API refuses to
   * delete it (version_installed). The uninstall is a step of the one
   * action, as the prototype shows it (x41): one toast, "Deleting your 2
   * versions…" over "The installed version is uninstalled first.", which
   * the reset carries on in, and no toast of the uninstall's own.
   */
  const takeServers = () => {
    const ids = unpushed.map((v) => v.id);
    const installed = unpushed.some((v) => v.installed);
    if (!installed) return reset(ids, false);
    const toastId = `use-servers-${projectId}-${Date.now()}`;
    return uninstallJob
      .mutateAsync(
        {
          input: undefined,
          words: {
            running: `Deleting ${yourVersions(ids.length)}…`,
            description: UNINSTALLED_FIRST,
            toastId,
            completed: () => null,
          },
        },
        {
          onSuccess: (answer) => {
            const jobId = answer?.job?.id;
            if (jobId) {
              setStep(projectId, {
                kind: 'uninstall-then-reset',
                jobId,
                unpushed: ids,
                toastId,
              });
            }
          },
        },
      )
      .catch((error) =>
        errorToast('Couldn’t use the server’s versions', error),
      );
  };

  /** "Keep mine" on the tag banner: nothing is sent (assumption 48). */
  const keepTags = () =>
    toast.add({
      title: 'Your tags stay on this machine',
      description: 'Your next push asks again.',
    });

  const open = (dialog: SyncDialog) => openDialog(projectId, dialog);
  const close = () => closeDialog(projectId);

  return {
    project,
    versions: all,
    unpushed,
    checking: check.isPending,
    refreshing: refresh.isPending,
    starting:
      pushJob.isPending ||
      pullJob.isPending ||
      rebaseJob.isPending ||
      resetJob.isPending ||
      uninstallJob.isPending,
    requestPush,
    push,
    requestPull,
    refreshQuietly: refresh.mutate,
    pull,
    pullResettingTags,
    requestPullKeepingTags,
    keepMine,
    pushRebased,
    takeServers,
    reset,
    keepTags,
    open,
    close,
  };
}
