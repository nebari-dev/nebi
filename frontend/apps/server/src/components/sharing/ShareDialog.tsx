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
import type { Project } from '@/api/projects';

export interface ShareDialogProps {
  /** The project whose access the dialog shows and changes. */
  project: Project;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/**
 * The share dialog of a project on the server, opened by "Share" and by
 * "Manage access" in a row of the project list.
 *
 * A placeholder: part 6 of https://github.com/nebari-dev/nebi/issues/742
 * builds the dialog (the shared one in packages/ui, wired to the access
 * endpoints) and replaces this file's body. The list opens it through this
 * one component and these props. `project.role` is the caller's role
 * (`owner` for a server admin), which decides whether the dialog can change
 * access. On `not_found` or `forbidden` the dialog closes and calls
 * `dropProject` (src/hooks/useProjects.ts) so the row leaves the list.
 */
export function ShareDialog({ project, open, onOpenChange }: ShareDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-[520px]">
        <DialogHeader>
          <DialogTitle>Share {project.name}</DialogTitle>
          <DialogDescription>
            People and groups you add can open this project on the server.
          </DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Done
          </DialogClose>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
