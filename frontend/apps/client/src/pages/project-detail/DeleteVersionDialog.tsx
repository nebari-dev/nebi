// "Delete this version?" (screens/x43-delete-version-not-installed--dialog)
// and, for the installed version, "Uninstall and delete this version?"
// (c59-delete-version--dialog). The API refuses to delete the installed
// version (version_installed), so the second one starts the uninstall
// job, waits for it in the dialog, then deletes. A published version is
// refused with version_published: the dialog then offers to delete it and
// forget its publications, which the registry keeps.
import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { toast } from '@nebi/ui/components/ui/toast';
import { versionName } from '@nebi/ui/lib/version-name';
import { type RefObject, useEffect, useState } from 'react';
import { ApiError } from '@/api/errors';
import { useJob } from '@/hooks/useJobs';
import { errorText, jobErrorText } from '@/lib/errors';
import { isActiveStatus } from '@/lib/polling';
import { useDeleteVersion, useUninstallVersion } from './hooks';
import type { PageVersion } from './model';
import { useProjectPageState } from './store';
import { VersionCard } from './VersionCard';

interface DeleteVersionDialogProps {
  projectId: string;
  version: PageVersion;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called once the version is deleted. */
  onDeleted: () => void;
  finalFocus?: RefObject<HTMLElement | null>;
}

export function DeleteVersionDialog({
  projectId,
  version,
  open,
  onOpenChange,
  onDeleted,
  finalFocus,
}: DeleteVersionDialogProps) {
  const installed = !!version.installed;
  const uninstall = useUninstallVersion(projectId, version);
  const remove = useDeleteVersion(projectId, () => {
    toast.add({
      type: 'success',
      title: 'Version deleted',
      description: versionName(version),
    });
    onOpenChange(false);
    // deletingVersion stays set until this unmounts (the cleanup below):
    // the details must not read the deleted version again.
    onDeleted();
  });
  const [uninstallJobId, setUninstallJobId] = useState<string>();
  const uninstallJob = useJob(uninstallJobId);
  const { reset: resetUninstall } = uninstall;
  const { reset: resetRemove } = remove;
  useEffect(() => {
    if (!open) {
      resetUninstall();
      resetRemove();
      setUninstallJobId(undefined);
    }
  }, [open, resetUninstall, resetRemove]);

  // A delete is asked for, then sent from an effect: by then the details
  // have stopped reading the version's spec and packages (deletingVersion),
  // so a refetch, such as the one when the uninstall job ends, can't run
  // into the deleted version's 404.
  const setDeleting = useProjectPageState((s) => s.setDeletingVersion);
  const [request, setRequest] = useState<{ forget: boolean } | null>(null);
  useEffect(() => () => setDeleting(null), [setDeleting]);
  const deleteNow = (forgetPublications = false) => {
    setDeleting(version.id);
    setRequest({ forget: forgetPublications });
  };
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs once per request.
  useEffect(() => {
    if (!request) return;
    remove.mutate(
      { versionId: version.id, forgetPublications: request.forget },
      {
        onError: () => setDeleting(null),
        onSettled: () => setRequest(null),
      },
    );
  }, [request]);

  // Uninstall first, then delete once the uninstall job completed.
  const jobStatus = uninstallJob.data?.status;
  const jobDone = !!uninstallJobId && !!jobStatus && !isActiveStatus(jobStatus);
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs once when the uninstall ends.
  useEffect(() => {
    if (jobDone && jobStatus === 'completed' && remove.isIdle) deleteNow();
  }, [jobDone]);

  const waiting = !!uninstallJobId && !jobDone;
  const jobFailed = jobDone && jobStatus !== 'completed';
  const error = uninstall.error ?? remove.error;
  const published =
    remove.error instanceof ApiError &&
    remove.error.code === 'version_published';

  const start = () => {
    if (!installed) {
      deleteNow();
      return;
    }
    uninstall.mutate(undefined, {
      onSuccess: (answer) => setUninstallJobId(answer?.job?.id),
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]" finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>
            {installed
              ? 'Uninstall and delete this version?'
              : 'Delete this version?'}
          </DialogTitle>
          <DialogDescription>
            {installed ? 'It’s uninstalled first, then deleted. ' : null}
            It’s only on this machine and can’t be recovered.
          </DialogDescription>
        </DialogHeader>
        <VersionCard version={version} />
        {error ? (
          <Banner
            variant="destructive"
            title="Couldn’t delete the version"
            description={
              published
                ? `${errorText(error)} Deleting it forgets where it was published; the registry keeps it.`
                : errorText(error)
            }
          />
        ) : null}
        {jobFailed && uninstallJob.data ? (
          <Banner
            variant="destructive"
            title="Couldn’t uninstall"
            description={jobErrorText(uninstallJob.data)}
          />
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          {published ? (
            <Button
              variant="destructive"
              loading={remove.isPending}
              onClick={() => deleteNow(true)}
            >
              Delete and forget publications
            </Button>
          ) : (
            <Button
              variant="destructive"
              loading={uninstall.isPending || waiting || remove.isPending}
              loadingText={
                waiting
                  ? 'Uninstalling…'
                  : remove.isPending
                    ? 'Deleting…'
                    : undefined
              }
              disabled={jobFailed}
              onClick={start}
            >
              {installed ? 'Uninstall and delete' : 'Delete version'}
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
