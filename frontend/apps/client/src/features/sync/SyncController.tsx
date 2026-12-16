// The sync dialogs of a project and what follows its sync jobs, mounted
// once on the project page (in the header's Pull slot, which is there for
// every project, linked or not). The controls (Push to server, Pull, the
// rail's Choose) open a dialog through the sync store; this renders it.
// When a job this window started for the project ends, it runs the next
// step: a push refused for new versions on the server (not_latest), for
// tags that differ (tag_conflict) or for a taken name (server_name_taken)
// opens the dialog that settles it; "Keep mine and push" pushes the
// rebased version; "Use the server's" deletes after the uninstall; and the
// page moves off a version that a rebase or a reset replaced.
//
// Opening a linked project reads the server's line once (POST
// /projects/{id}/sync/refresh), so its banners and the versions on the
// server only are current; pulling them stays the background pull's
// (assumption 9 of https://github.com/nebari-dev/nebi/issues/740).
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { type QueryClient, useQueryClient } from '@tanstack/react-query';
import { useEffect, useLayoutEffect, useRef } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import type { VersionList } from '@/api/versions';
import { ServerLinkDetails } from '@/features/server-import/ServerLinkDetails';
import { useJob } from '@/hooks/useJobs';
import { useServerActions } from '@/hooks/useServerActions';
import { useKnownServerProjects } from '@/hooks/useServerProjects';
import { versionKeys } from '@/hooks/useVersions';
import { isActiveStatus } from '@/lib/polling';
import { FirstPushDialog } from './FirstPushDialog';
import { useSyncActions } from './hooks';
import { type SyncDialog, useSyncState } from './store';
import { TagsDialog } from './TagsDialog';
import { VersionsDialog } from './VersionsDialog';
import { missingOf, rebaseResult, tagsOf } from './words';

export function SyncController({ projectId }: { projectId: string }) {
  const actions = useSyncActions(projectId);
  const dialog = useSyncState((s) => s.dialogs[projectId]);
  const server = useServerActions();
  const linked = (actions.project?.server_links ?? []).some((l) => l.active);
  useFollowUps(projectId, actions);

  // Read the server's line once when a linked project opens.
  const refreshed = useRef(false);
  const { refreshQuietly } = actions;
  useEffect(() => {
    if (refreshed.current || !linked || !server.available) return;
    refreshed.current = true;
    refreshQuietly();
  }, [linked, server.available, refreshQuietly]);

  // The last dialog stays rendered while it closes.
  const last = useRef<SyncDialog | undefined>(dialog);
  if (dialog) last.current = dialog;
  const shown = dialog ?? last.current;
  const onOpenChange = (open: boolean) => {
    if (!open) actions.close();
  };

  return (
    <>
      <VersionsDialog
        projectId={projectId}
        open={dialog?.kind === 'versions'}
        onOpenChange={onOpenChange}
        missing={shown?.kind === 'versions' ? shown.missing : []}
        unpushed={actions.unpushed}
        pushVersionId={
          shown?.kind === 'versions' ? shown.push?.versionId : undefined
        }
        onKeepMine={() =>
          void actions.keepMine(
            shown?.kind === 'versions' ? shown.push?.versionId : undefined,
          )
        }
        onUseServers={() => void actions.takeServers()}
      />
      <TagsDialog
        open={dialog?.kind === 'tags'}
        onOpenChange={onOpenChange}
        mode={shown?.kind === 'tags' ? shown.mode : 'banner'}
        tags={shown?.kind === 'tags' ? shown.tags : []}
        versions={actions.versions}
        onKeepMine={() => {
          if (shown?.kind !== 'tags') return;
          if (shown.mode === 'push') {
            void actions
              .push(shown.versionId ?? '', { overwrite: shown.tags })
              .catch(() => undefined);
          } else if (shown.mode === 'pull') {
            void actions.requestPullKeepingTags();
          } else {
            actions.keepTags();
          }
        }}
        onUseServers={() => {
          if (shown?.kind !== 'tags') return;
          void actions.pullResettingTags(shown.tags);
        }}
      />
      <FirstPush
        projectId={projectId}
        open={dialog?.kind === 'first-push'}
        dialog={shown?.kind === 'first-push' ? shown : undefined}
        onOpenChange={onOpenChange}
        actions={actions}
      />
      <Dialog open={dialog?.kind === 'link'} onOpenChange={onOpenChange}>
        <DialogContent className="max-w-[560px]">
          <DialogHeader>
            <DialogTitle>Server link</DialogTitle>
          </DialogHeader>
          {shown?.kind === 'link' ? (
            <ServerLinkDetails projectId={projectId} />
          ) : null}
          <DialogFooter>
            <DialogClose render={<Button variant="secondary" />}>
              Close
            </DialogClose>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

function FirstPush({
  open,
  dialog,
  onOpenChange,
  actions,
}: {
  projectId: string;
  open: boolean;
  dialog: Extract<SyncDialog, { kind: 'first-push' }> | undefined;
  onOpenChange: (open: boolean) => void;
  actions: ReturnType<typeof useSyncActions>;
}) {
  const known = useKnownServerProjects(open);
  return (
    <FirstPushDialog
      open={open}
      onOpenChange={onOpenChange}
      name={dialog?.name ?? actions.project?.name ?? ''}
      taken={dialog?.taken ?? []}
      known={(known.data?.projects ?? []).map((p) => p.name ?? '')}
      onPush={(serverName) =>
        actions.push(dialog?.versionId ?? '', { serverName })
      }
    />
  );
}

/** Runs the step that follows a sync job of the project when it ends. */
function useFollowUps(
  projectId: string,
  actions: ReturnType<typeof useSyncActions>,
) {
  const step = useSyncState((s) => s.steps[projectId]);
  const setStep = useSyncState((s) => s.setStep);
  const openDialog = useSyncState((s) => s.openDialog);
  const job = useJob(step?.jobId).data;
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { version: shownRef } = useParams();
  const ended =
    !!step && !!job && job.id === step.jobId && !isActiveStatus(job.status);

  // A layout effect: it runs before the passive effect of the job's toast
  // invalidates the project's versions, so the page never refetches a
  // version that a rebase replaced or a reset deleted (a 404).
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs once when the step's job ends.
  useLayoutEffect(() => {
    if (!ended || !step || !job) return;
    setStep(projectId, null);
    const completed = job.status === 'completed';
    if (completed && step.kind === 'rebase') {
      forgetVersions(queryClient, projectId, rebaseResult(job));
    } else if (completed && step.kind === 'reset') {
      forgetVersions(
        queryClient,
        projectId,
        new Map(step.unpushed.map((id) => [id, null])),
      );
    }
    const onPage = (ids: string[]) =>
      !!shownRef &&
      ids.some((id) => id === shownRef || id.startsWith(shownRef));
    switch (step.kind) {
      case 'push': {
        if (completed || job.status !== 'failed') return;
        const details = job.error_details ?? {};
        if (job.error_code === 'not_latest') {
          openDialog(projectId, {
            kind: 'versions',
            push: { versionId: step.versionId },
            missing: missingOf(details),
          });
        } else if (job.error_code === 'tag_conflict') {
          openDialog(projectId, {
            kind: 'tags',
            mode: 'push',
            versionId: step.versionId,
            tags: tagsOf(details),
          });
        } else if (job.error_code === 'server_name_taken' && step.serverName) {
          openDialog(projectId, {
            kind: 'first-push',
            versionId: step.versionId,
            name: step.serverName,
            taken: [step.serverName],
          });
        }
        return;
      }
      case 'rebase': {
        if (!completed) return;
        const moved = rebaseResult(job);
        const newPush = step.thenPush ? moved.get(step.thenPush) : undefined;
        const shownOld = [...moved.keys()].find((id) => onPage([id]));
        const target = newPush ?? (shownOld ? moved.get(shownOld) : undefined);
        if (target && (newPush || shownOld)) {
          navigate(`/projects/${projectId}/versions/${target}`, {
            replace: true,
          });
        }
        if (newPush) void actions.pushRebased(newPush, step.count, step.left);
        return;
      }
      case 'uninstall-then-reset': {
        if (completed) void actions.reset(step.unpushed, true, step.toastId);
        return;
      }
      case 'reset': {
        if (completed && onPage(step.unpushed)) {
          navigate(`/projects/${projectId}`, { replace: true });
        }
        return;
      }
    }
  }, [ended]);
}

/**
 * Takes versions that a job replaced (old ID to new) or deleted (to null)
 * out of the cached version list and drops their cached details, before
 * the list is read again.
 */
function forgetVersions(
  queryClient: QueryClient,
  projectId: string,
  ids: Map<string, string | null>,
) {
  if (!ids.size) return;
  queryClient.setQueryData<VersionList>(versionKeys.list(projectId), (list) =>
    list
      ? {
          ...list,
          versions: (list.versions ?? []).flatMap((v) => {
            if (!v.id || !ids.has(v.id)) return [v];
            const next = ids.get(v.id);
            return next ? [{ ...v, id: next }] : [];
          }),
        }
      : list,
  );
  for (const id of ids.keys()) {
    for (const key of [
      versionKeys.detail(projectId, id),
      versionKeys.spec(projectId, id),
      [...versionKeys.project(projectId), 'packages', id],
      [...versionKeys.project(projectId), 'file', id],
    ]) {
      queryClient.removeQueries({ queryKey: key });
    }
  }
}
