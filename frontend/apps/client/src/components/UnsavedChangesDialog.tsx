import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import type { UnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard';

interface UnsavedChangesDialogProps {
  guard: UnsavedChangesGuard;
  /** "Discard new project?" */
  title?: string;
  /** "Any filled data will be discarded." */
  description?: string;
}

/**
 * The question a guarded page asks before leaving, as the prototype's
 * "Discard new project?" dialog: Go back, or Discard.
 */
export function UnsavedChangesDialog({
  guard,
  title = 'Discard your changes?',
  description = 'Any filled data will be discarded.',
}: UnsavedChangesDialogProps) {
  return (
    <Dialog
      open={guard.asking}
      onOpenChange={(open) => {
        if (!open) guard.stay();
      }}
    >
      <DialogContent className="max-w-[520px]">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <p className="text-muted-foreground-strong text-sm">{description}</p>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Go back
          </DialogClose>
          <Button variant="destructive" onClick={guard.leave}>
            Discard
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
