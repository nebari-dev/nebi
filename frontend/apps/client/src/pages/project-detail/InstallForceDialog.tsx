// An install refused with working_copy_modified: the project folder has
// changes that are in no version, and installing writes over them. The
// prototype has no such state; the dialog is in its language, and the
// install is sent again with force.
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
import { VersionName } from '@nebi/ui/components/version-name';
import type { RefObject } from 'react';
import type { PageVersion } from './model';

interface InstallForceDialogProps {
  version: PageVersion;
  projectPath: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onConfirm: () => void;
  finalFocus?: RefObject<HTMLElement | null>;
}

export function InstallForceDialog({
  version,
  projectPath,
  open,
  onOpenChange,
  onConfirm,
  finalFocus,
}: InstallForceDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]" finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>Install over your changes?</DialogTitle>
          <DialogDescription>
            The project folder has changes that aren’t in a version.
          </DialogDescription>
        </DialogHeader>
        <p className="text-foreground text-sm">
          Installing <VersionName version={version} /> writes its pixi.toml and
          pixi.lock to <span className="break-all">{projectPath}</span>, and
          your changes to them are lost. To keep them, cancel and save them as a
          version first.
        </p>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button variant="destructive" onClick={onConfirm}>
            Install anyway
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
