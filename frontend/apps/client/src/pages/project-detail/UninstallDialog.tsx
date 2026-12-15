// "Uninstall this version?" (screens/c21-uninstall-confirmation): how much
// it frees, the version, what happens, Cancel and Uninstall. The uninstall
// is a job, watched by the shell's toasts.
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
import { type RefObject, useEffect } from 'react';
import { errorText } from '@/lib/errors';
import { useUninstallVersion } from './hooks';
import type { PageVersion } from './model';
import { VersionCard } from './VersionCard';

interface UninstallDialogProps {
  projectId: string;
  version: PageVersion;
  /** The size on disk, "1.2 GB", or null when it is not known. */
  size: string | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  finalFocus?: RefObject<HTMLElement | null>;
}

export function UninstallDialog({
  projectId,
  version,
  size,
  open,
  onOpenChange,
  finalFocus,
}: UninstallDialogProps) {
  const uninstall = useUninstallVersion(projectId, version, size);
  const { reset } = uninstall;
  useEffect(() => {
    if (!open) reset();
  }, [open, reset]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]" finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>Uninstall this version?</DialogTitle>
          {size ? (
            <DialogDescription>Frees {size} on this machine.</DialogDescription>
          ) : null}
        </DialogHeader>
        <VersionCard version={version} />
        <p className="text-foreground text-sm">
          The environment is removed from disk. The project and all its versions
          stay, and Nebi remembers this version so you can install it again.
        </p>
        {uninstall.error ? (
          <Banner
            variant="destructive"
            title="Couldn’t uninstall"
            description={errorText(uninstall.error)}
          />
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button
            loading={uninstall.isPending}
            onClick={() =>
              uninstall.mutate(undefined, {
                onSuccess: () => onOpenChange(false),
              })
            }
          >
            Uninstall
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
