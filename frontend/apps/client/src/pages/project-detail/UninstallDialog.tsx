// "Uninstall this version?" (screens/c21-uninstall-confirmation, and the
// same dialog from a row of the projects list, x02): how much it frees,
// the version, what happens, Cancel and Uninstall. The one dialog for both
// places. The uninstall is a job, watched by the shell's toasts.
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
import { TriangleAlert } from 'lucide-react';
import { type RefObject, useEffect } from 'react';
import { errorText } from '@/lib/errors';
import { useUninstallVersion } from './hooks';
import { type CardVersion, VersionCard } from './VersionCard';

interface UninstallDialogProps {
  projectId: string;
  /** The installed version; null while the list's row has none to show. */
  version: CardVersion | null;
  /** The size on disk, "1.2 GB", or null when it is not known. */
  size: string | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called once the dialog is closed and its exit animation ended. */
  onClosed?: () => void;
  finalFocus?: RefObject<HTMLElement | null>;
}

export function UninstallDialog({
  projectId,
  version,
  size,
  open,
  onOpenChange,
  onClosed,
  finalFocus,
}: UninstallDialogProps) {
  const uninstall = useUninstallVersion(projectId, version ?? undefined, size);
  const { reset } = uninstall;
  useEffect(() => {
    if (!open) reset();
  }, [open, reset]);
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      onOpenChangeComplete={(next) => {
        if (!next) onClosed?.();
      }}
    >
      <DialogContent
        className="max-w-[520px] grid-cols-[minmax(0,1fr)]"
        finalFocus={finalFocus}
      >
        <DialogHeader>
          <DialogTitle>Uninstall this version?</DialogTitle>
          {size ? (
            <DialogDescription>Frees {size} on this machine.</DialogDescription>
          ) : null}
        </DialogHeader>
        {version ? <VersionCard version={version} /> : null}
        <p className="text-foreground text-sm">
          The environment is removed from disk. The project and all its versions
          stay, and Nebi remembers this version so you can install it again.
        </p>
        {uninstall.error ? (
          <Banner
            variant="destructive"
            icon={<TriangleAlert aria-hidden="true" />}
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
