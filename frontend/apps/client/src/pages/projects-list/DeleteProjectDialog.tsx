// "Delete this project?", opened from a row's menu. The prototype has no
// design for it (its Delete project raises "isn’t in the prototype yet"),
// so it is built in the look of the prototype's "Delete this version?":
// what is lost, the project's row, one option (also delete the folder, the
// API's delete_files), Cancel and a destructive Delete project. Every
// refusal of DELETE /projects/{id} shows: protected_path and path_taken at
// the option, the rest in the dialog.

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
import { TriangleAlert } from 'lucide-react';
import { useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { ApiError } from '@/api/errors';
import type { ProjectSummary } from '@/api/types';
import { errorText, fieldError } from '@/lib/errors';
import { useDeleteFromList } from './hooks';
import { serverProjectName } from './listModel';

interface DeleteProjectDialogProps {
  project: ProjectSummary;
  onClose: () => void;
}

export function DeleteProjectDialog({
  project,
  onClose,
}: DeleteProjectDialogProps) {
  const remove = useDeleteFromList(project);
  const [deleteFiles, setDeleteFiles] = useState(false);
  const optionId = useId();
  const hintId = useId();
  const errorId = useId();
  const name = project.name ?? '';
  const onServer = serverProjectName(project) !== null;
  const atOption = fieldError(remove.error, 'path');
  const busyJob = busyJobId(remove.error);

  const submit = () =>
    remove.mutate(deleteFiles, {
      onSuccess: (answer) => {
        if (!answer) {
          toast.add({
            type: 'success',
            title: 'Project deleted',
            description: `${name} is no longer on this machine. Its files stay in ${project.path}.`,
          });
        }
        onClose();
      },
    });

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-[520px]">
        <DialogHeader>
          <DialogTitle>Delete this project?</DialogTitle>
          <DialogDescription>
            Its versions on this machine are deleted and can’t be recovered.
            {onServer ? ' The project on the server stays.' : ''}
          </DialogDescription>
        </DialogHeader>
        <ul className="divide-y divide-border rounded-md border border-border">
          <li className="flex items-center gap-3 px-3 py-2.5">
            <span className="shrink-0 font-medium text-foreground text-sm">
              {name}
            </span>
            <code
              className="min-w-0 flex-1 truncate text-right font-mono text-muted-foreground text-xs!"
              title={project.path}
            >
              {project.path}
            </code>
          </li>
        </ul>
        <div className="flex flex-col gap-1.5">
          <div className="flex items-start gap-2.5">
            <input
              id={optionId}
              type="checkbox"
              checked={deleteFiles}
              onChange={(event) => setDeleteFiles(event.target.checked)}
              aria-describedby={atOption ? `${hintId} ${errorId}` : hintId}
              aria-invalid={atOption ? true : undefined}
              className="mt-0.5 size-4 shrink-0 accent-primary"
            />
            <div className="flex flex-col gap-0.5">
              <label
                htmlFor={optionId}
                className="font-medium text-foreground text-sm"
              >
                Also delete the project folder
              </label>
              <p id={hintId} className="text-muted-foreground text-sm">
                Removes the folder and everything in it, including files Nebi
                didn’t write. Without this, the files stay on disk.
              </p>
            </div>
          </div>
          {atOption ? (
            <p
              id={errorId}
              className="ml-6.5 text-destructive-foreground text-sm"
            >
              {atOption}
            </p>
          ) : null}
        </div>
        {remove.isError && !atOption ? (
          <Banner
            variant="destructive"
            icon={<TriangleAlert aria-hidden="true" />}
            title="Couldn’t delete the project"
            description={errorText(remove.error)}
            action={
              busyJob ? (
                <Button
                  variant="secondary"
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
          <Button
            variant="destructive"
            loading={remove.isPending}
            onClick={submit}
          >
            Delete project
          </Button>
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
