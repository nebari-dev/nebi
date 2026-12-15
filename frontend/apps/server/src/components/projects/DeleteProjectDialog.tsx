import { Field } from '@base-ui/react/field';
import { Alert, AlertDescription } from '@nebi/ui/components/ui/alert';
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
import { Input } from '@nebi/ui/components/ui/input';
import { useToastManager } from '@nebi/ui/components/ui/toast';
import { CircleAlert } from 'lucide-react';
import { type FormEvent, useState } from 'react';
import {
  DELETE_PROJECT_MESSAGES,
  isApiError,
  refusalMessage,
} from '@/api/errors';
import type { Project } from '@/api/projects';
import { useDeleteProject } from '@/hooks/useProjects';

interface DeleteProjectDialogProps {
  project: Project;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/** "3 versions are", "1 version is". */
function versionsAre(count: number): string {
  return count === 1 ? '1 version is' : `${count} versions are`;
}

/**
 * "Delete from server…": asks for the project's name, says how many
 * versions go and that machines which imported the project keep their
 * copies, then deletes it (https://github.com/nebari-dev/nebi/issues/742,
 * assumption 33). The delete cannot be undone. A refusal stays in the
 * dialog, except `not_found`: the project is gone already, so the dialog
 * closes and its row leaves the list.
 */
export function DeleteProjectDialog({
  project,
  open,
  onOpenChange,
}: DeleteProjectDialogProps) {
  const [typed, setTyped] = useState('');
  const remove = useDeleteProject();
  const toasts = useToastManager();
  const confirmed = typed.trim() === project.name;

  const close = (next: boolean) => {
    if (remove.isPending) return;
    if (!next) {
      setTyped('');
      remove.reset();
    }
    onOpenChange(next);
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!confirmed || remove.isPending) return;
    remove.mutate(project, {
      onSuccess: () => {
        close(false);
        toasts.add({
          type: 'success',
          title: 'Project deleted',
          description: `${project.name} was deleted from the server.`,
        });
      },
      onError: (error) => {
        if (isApiError(error) && error.code === 'not_found') {
          close(false);
          toasts.add({
            type: 'info',
            title: 'Project already deleted',
            description: `${project.name} is no longer on the server.`,
          });
        }
      },
    });
  };

  const refusal =
    remove.isError &&
    !(isApiError(remove.error) && remove.error.code === 'not_found')
      ? refusalMessage(remove.error, DELETE_PROJECT_MESSAGES)
      : null;

  return (
    <Dialog open={open} onOpenChange={close}>
      <DialogContent className="max-w-[520px]">
        <form className="grid gap-4" onSubmit={submit} noValidate>
          <DialogHeader>
            <DialogTitle>Delete {project.name} from the server?</DialogTitle>
            <DialogDescription>
              {`Its ${versionsAre(project.version_count)} deleted with it, for everyone, and can’t be recovered. Machines that imported it keep their copies.`}
            </DialogDescription>
          </DialogHeader>
          <Field.Root
            data-slot="field"
            className="flex w-full min-w-0 flex-col gap-1"
          >
            <Field.Label
              data-slot="field-label"
              className="font-medium text-foreground text-sm"
            >
              {`Type ${project.name} to confirm`}
            </Field.Label>
            <Input
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
              autoComplete="off"
              spellCheck={false}
              autoFocus
            />
          </Field.Root>
          {refusal ? (
            <Alert variant="destructive">
              <CircleAlert aria-hidden="true" />
              <AlertDescription>{refusal}</AlertDescription>
            </Alert>
          ) : null}
          <DialogFooter>
            <DialogClose
              disabled={remove.isPending}
              render={<Button variant="secondary" />}
            >
              Cancel
            </DialogClose>
            <Button
              variant="destructive"
              render={<button type="submit" />}
              disabled={!confirmed}
              loading={remove.isPending}
              loadingText="Deleting…"
            >
              Delete from server
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
