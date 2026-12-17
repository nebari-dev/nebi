// "Delete this project?", the one dialog for deleting a project, opened by
// Delete project in the project page's header and by a row's menu in the
// projects list. The prototype does not build it (it raises "Delete
// project isn’t in the prototype yet", screens/x14-project-delete-project),
// so it is built from the client API in the look of the prototype's
// "Delete this version?" (screens/x43): what is lost, the project's card
// (its name and path), one option, Cancel and a destructive Delete project.
//
// DELETE /projects/{id} removes the project's records and keeps its
// folder; with the option (delete_files) a job removes the folder with
// everything in it. A folder Nebi will not delete (protected_path) or that
// holds another project (path_taken) can still be deleted from Nebi with
// its files kept. A project that has a job running (project_busy) links to
// that job.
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
import { type RefObject, useEffect, useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import { errorText } from '@/lib/errors';
import { useDeleteProject } from './hooks';

interface DeleteProjectDialogProps {
  project: { id?: string; name?: string; path?: string };
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Called once the dialog is closed and its exit animation ended. */
  onClosed?: () => void;
  /** Runs once the project is deleted, or its folder's delete job accepted. */
  onDeleted?: () => void;
  finalFocus?: RefObject<HTMLElement | null>;
}

export function DeleteProjectDialog({
  project,
  open,
  onOpenChange,
  onClosed,
  onDeleted,
  finalFocus,
}: DeleteProjectDialogProps) {
  const id = project.id ?? '';
  const name = project.name ?? '';
  const path = project.path ?? '';
  const remove = useDeleteProject(id, name);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const optionId = useId();
  const hintId = useId();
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
        onDeleted?.();
      },
    });

  const code = remove.error instanceof ApiError ? remove.error.code : '';
  const keepFilesInstead = code === 'protected_path' || code === 'path_taken';
  const busyJob = busyJobId(remove.error);

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      onOpenChangeComplete={(next) => {
        if (!next) onClosed?.();
      }}
    >
      {/* minmax(0, 1fr): a long name or path wraps in its card instead of
          widening the grid and pushing the buttons out of the dialog. */}
      <DialogContent
        className="max-w-[520px] grid-cols-[minmax(0,1fr)]"
        finalFocus={finalFocus}
      >
        <DialogHeader>
          <DialogTitle>Delete this project?</DialogTitle>
          <DialogDescription>
            The project and all its versions are removed from Nebi on this
            machine. Nothing is removed from the server or a registry.
          </DialogDescription>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-0.5 rounded-md border border-border-strong px-3 py-2.5">
          <span className="min-w-0 truncate font-medium text-foreground text-sm">
            {name}
          </span>
          <code className="min-w-0 break-all font-mono text-muted-foreground text-xs">
            {path}
          </code>
        </div>
        <div className="flex items-start gap-2.5">
          <input
            id={optionId}
            type="checkbox"
            checked={deleteFiles}
            onChange={(event) => setDeleteFiles(event.target.checked)}
            aria-describedby={hintId}
            className="mt-0.5 size-4 shrink-0 accent-primary"
          />
          <div className="flex min-w-0 flex-col gap-0.5">
            <label
              htmlFor={optionId}
              className="font-medium text-foreground text-sm"
            >
              Also delete the project folder
            </label>
            <p id={hintId} className="text-muted-foreground-strong text-sm">
              Removes the folder and everything in it, including files Nebi
              didn’t write. Without this, the files stay on disk.
            </p>
          </div>
        </div>
        {remove.error ? (
          <Banner
            variant="destructive"
            icon={<TriangleAlert aria-hidden="true" />}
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
              busyJob ? (
                <Button
                  variant="outline"
                  size="xs"
                  render={<Link to={`/jobs/${busyJob}`} />}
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

/** The job that keeps the project busy, from project_busy's details. */
function busyJobId(error: unknown): string | null {
  if (!(error instanceof ApiError) || error.code !== 'project_busy') {
    return null;
  }
  const ids = error.details.job_ids;
  return Array.isArray(ids) && typeof ids[0] === 'string' ? ids[0] : null;
}
