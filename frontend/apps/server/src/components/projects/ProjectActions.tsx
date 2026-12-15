import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import { Button } from '@nebi/ui/components/ui/button';
import {
  ButtonGroup,
  ButtonGroupSeparator,
} from '@nebi/ui/components/ui/button-group';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
} from '@nebi/ui/components/ui/dropdown-menu';
import { Ellipsis, Trash2, Users } from 'lucide-react';
import type { Project } from '@/api/projects';

interface ProjectActionsProps {
  project: Project;
  /** Whether the caller may delete the project: an owner or an admin. */
  canDelete: boolean;
  /** Opens the share dialog: "Share" and "Manage access" both do. */
  onShare: (project: Project) => void;
  /** Opens the delete confirmation. */
  onDelete: (project: Project) => void;
}

/**
 * The Actions cell of a row, as the prototype has it: "Share", and a "…"
 * menu with "Manage access" and "Delete from server…". Delete is offered to
 * owners and admins only (https://github.com/nebari-dev/nebi/issues/742,
 * "Screens").
 */
export function ProjectActions({
  project,
  canDelete,
  onShare,
  onDelete,
}: ProjectActionsProps) {
  return (
    <ButtonGroup aria-label={`Actions for ${project.name}`}>
      <Button variant="outline" onClick={() => onShare(project)}>
        Share
      </Button>
      <ButtonGroupSeparator />
      <DropdownMenu>
        <MenuPrimitive.Trigger
          render={
            <Button
              variant="outline"
              size="icon"
              aria-label={`More actions for ${project.name}`}
            />
          }
        >
          <Ellipsis aria-hidden="true" />
        </MenuPrimitive.Trigger>
        <DropdownMenuPortal>
          <DropdownMenuContent
            align="end"
            aria-label={`More actions for ${project.name}`}
          >
            <DropdownMenuItem onClick={() => onShare(project)}>
              <Users aria-hidden="true" />
              Manage access
            </DropdownMenuItem>
            {canDelete ? (
              <DropdownMenuItem
                variant="destructive"
                onClick={() => onDelete(project)}
              >
                <Trash2 aria-hidden="true" />
                Delete from server…
              </DropdownMenuItem>
            ) : null}
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenu>
    </ButtonGroup>
  );
}
