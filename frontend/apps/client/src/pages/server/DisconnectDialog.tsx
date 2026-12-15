// "Disconnect from <host>?", as the prototype has it. DELETE /server
// forgets the connection, its tokens and the copy of the project list; the
// projects keep their links and pick them up when this server is connected
// again, so they stop syncing until then.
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
import { useQueryClient } from '@tanstack/react-query';
import { TriangleAlert } from 'lucide-react';
import { isApiError } from '@/api/errors';
import { useDisconnectServer } from '@/hooks/useServer';
import { errorText } from '@/lib/errors';

interface DisconnectDialogProps {
  host: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /**
   * Told when the disconnect starts (true) and when it failed (false), so
   * the page stops reading the server's list, which is refused once the
   * connection is gone.
   */
  onDisconnecting?: (disconnecting: boolean) => void;
}

export function DisconnectDialog({
  host,
  open,
  onOpenChange,
  onDisconnecting,
}: DisconnectDialogProps) {
  const disconnect = useDisconnectServer();
  const queryClient = useQueryClient();
  const done = () => {
    toast.add({
      title: `Disconnected from ${host}`,
      description: 'Imported projects stay on this machine and keep working.',
    });
    onOpenChange(false);
  };
  // mutateAsync, not mutate's callbacks: the connection is read again when
  // the call succeeds, which unmounts this dialog with the connected page,
  // and callbacks passed to mutate do not run after an unmount.
  const confirm = async () => {
    onDisconnecting?.(true);
    try {
      await disconnect.mutateAsync();
      done();
    } catch (error) {
      onDisconnecting?.(false);
      // Already gone, from the CLI say: the page catches up.
      if (isApiError(error) && error.code === 'not_connected') {
        void queryClient.invalidateQueries();
        onOpenChange(false);
      }
    }
  };
  const failed =
    disconnect.error &&
    !(isApiError(disconnect.error) && disconnect.error.code === 'not_connected')
      ? errorText(disconnect.error)
      : null;

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) disconnect.reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="max-w-[520px]" showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>Disconnect from {host}?</DialogTitle>
          <DialogDescription>
            Imported projects stay on this machine and keep working. They stop
            syncing until you connect again.
          </DialogDescription>
        </DialogHeader>
        {failed ? (
          <Banner
            variant="destructive"
            icon={<TriangleAlert aria-hidden="true" />}
            title="Couldn’t disconnect"
            description={failed}
          />
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button
            variant="destructive"
            loading={disconnect.isPending}
            loadingText="Disconnect"
            onClick={confirm}
          >
            Disconnect
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
