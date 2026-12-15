// "Delete project". The prototype does not build it (it raises "Delete
// project isn’t in the prototype yet", screens/x14-project-delete-project),
// so it is built from the client API in the prototype's dialog language,
// as "Uninstall this version?" is: DELETE /projects/{id} removes the
// project's records and keeps its folder, and with delete_files a job
// removes the folder with everything in it. A folder Nebi will not delete
// (protected_path) or that holds another project (path_taken) can still be
// deleted from Nebi with its files kept.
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
import { type RefObject, useEffect, useId, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { ProjectDetail } from '@/api/types';
import { errorText } from '@/lib/errors';
import { useDeleteProjectFromPage } from './hooks';

interface DeleteProjectDialogProps {
  project: ProjectDetail;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  finalFocus?: RefObject<HTMLElement | null>;
}

export function DeleteProjectDialog({
  project,
  open,
  onOpenChange,
  finalFocus,
}: DeleteProjectDialogProps) {
  const id = project.id ?? '';
  const name = project.name ?? '';
  const navigate = useNavigate();
  const remove = useDeleteProjectFromPage(id, name);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const checkbox = useId();
  const { reset } = remove;
  useEffect(() => {
    if (!open) {
      setDeleteFiles(false);
      reset();
    }
  }, [open, reset]);

  const run = (withFiles: boolean) =>
    remove.mutate(withFiles, {
      onSuccess: () => {
        onOpenChange(false);
        navigate('/projects');
      },
    });

  const code = remove.error instanceof ApiError ? remove.error.code : '';
  const keepFilesInstead = code === 'protected_path' || code === 'path_taken';
  const busyJobs =
    remove.error instanceof ApiError &&
    Array.isArray(remove.error.details.job_ids)
      ? (remove.error.details.job_ids as string[])
      : [];

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]" finalFocus={finalFocus}>
        <DialogHeader>
          <DialogTitle>Delete {name}?</DialogTitle>
          <DialogDescription>
            The project and all its versions are removed from Nebi on this
            machine. Nothing is removed from the server or a registry.
          </DialogDescription>
        </DialogHeader>
        <div className="flex items-start gap-3 rounded-md border border-border px-3 py-2.5">
          <input
            id={checkbox}
            type="checkbox"
            checked={deleteFiles}
            onChange={(e) => setDeleteFiles(e.target.checked)}
            className="mt-0.5 size-4 shrink-0 accent-primary"
          />
          <label htmlFor={checkbox} className="flex flex-col gap-0.5 text-sm">
            <span className="font-medium text-foreground">
              Also delete the project folder
            </span>
            <span className="break-all text-muted-foreground-strong">
              {project.path} and everything in it, also files Nebi didn’t write.
              This can’t be undone.
            </span>
          </label>
        </div>
        {remove.error ? (
          <Banner
            variant="destructive"
            title="Couldn’t delete the project"
            description={
              <>
                {errorText(remove.error)}
                {keepFilesInstead
                  ? ' You can still delete it from Nebi and keep its folder.'
                  : null}
              </>
            }
            action={
              busyJobs[0] ? (
                <Button
                  variant="outline"
                  size="xs"
                  render={<Link to={`/jobs/${busyJobs[0]}`} />}
                >
                  View job
                </Button>
              ) : undefined
            }
          />
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          {keepFilesInstead ? (
            <Button
              variant="destructive"
              loading={remove.isPending}
              onClick={() => run(false)}
            >
              Delete and keep the folder
            </Button>
          ) : (
            <Button
              variant="destructive"
              loading={remove.isPending}
              onClick={() => run(deleteFiles)}
            >
              Delete project
            </Button>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
