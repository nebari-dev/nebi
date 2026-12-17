// "Unlink <project> from the server?", as the prototype has it (c41).
// DELETE /projects/{id}/server-links/{link_id} removes the link and this
// machine's copy of the server's line; nothing changes here or on the
// server, and the next push creates a new server project. It is refused
// while a job of the project runs (project_busy).
import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { TriangleAlert } from 'lucide-react';
import { useRemoveServerLink } from '@/hooks/useProjects';
import { errorText } from '@/lib/errors';

interface UnlinkFromServerDialogProps {
  projectId: string;
  projectName: string;
  linkId: string;
  /** The host of the link's server, as the page names it. */
  host: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called once the dialog is closed and its exit animation ended. */
  onClosed?: () => void;
}

export function UnlinkFromServerDialog({
  projectId,
  projectName,
  linkId,
  host,
  open,
  onOpenChange,
  onClosed,
}: UnlinkFromServerDialogProps) {
  const unlink = useRemoveServerLink(projectId);
  return (
    <Dialog
      open={open}
      onOpenChangeComplete={(next) => {
        if (!next) onClosed?.();
      }}
      onOpenChange={(next) => {
        if (!next) unlink.reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="max-w-[520px]">
        <DialogHeader>
          <DialogTitle>Unlink {projectName} from the server?</DialogTitle>
        </DialogHeader>
        <div className="grid gap-2 text-foreground text-sm">
          <p>Versions and files on this machine are kept.</p>
          <p>
            The project stops syncing with {host || 'the server'}, and its next
            push creates a new project on the server.
          </p>
        </div>
        {unlink.error ? (
          <Banner
            variant="destructive"
            icon={<TriangleAlert aria-hidden="true" />}
            title={`Couldn’t unlink ${projectName}`}
            description={errorText(unlink.error)}
          />
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button
            variant="destructive"
            loading={unlink.isPending}
            loadingText="Unlink"
            onClick={() =>
              unlink.mutate(linkId, { onSuccess: () => onOpenChange(false) })
            }
          >
            Unlink
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
