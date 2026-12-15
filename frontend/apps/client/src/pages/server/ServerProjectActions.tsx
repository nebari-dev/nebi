// The Actions cell of a server project's row, as the prototype has it: a
// split button. Its first button is "Import and install" for a project
// that is not on this machine, "Open project" for one that is (a menu of
// the copies when there are several), and the import's progress while one
// of its copies is being created or installed. The menu has "Import" or
// "Import another copy", and "Manage access" for a project the user can
// push to (a slot of https://github.com/nebari-dev/nebi/issues/742).
import { Button } from '@nebi/ui/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuTrigger,
} from '@nebi/ui/components/ui/dropdown-menu';
import { ChevronDown } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import type {
  ImportKind,
  ServerProject,
} from '@/features/server-import/ImportServerProjectDialog';
import { ButtonGroup, ButtonGroupSeparator, DisabledReason } from './parts';
import { ManageAccessMenuItem } from './slots/share/ManageAccessMenuItem';

interface ServerProjectActionsProps {
  project: ServerProject;
  /** What a copy of the project on this machine is doing, by local ID. */
  localStates: Map<string, string | undefined>;
  /** An import of it, started here, has not made its copy yet. */
  importing?: boolean;
  /** Why imports are not possible now, or nothing when they are. */
  unavailable?: string;
  onImport: (project: ServerProject, kind: ImportKind) => void;
}

export function ServerProjectActions({
  project,
  localStates,
  importing = false,
  unavailable,
  onImport,
}: ServerProjectActionsProps) {
  const navigate = useNavigate();
  const name = project.name ?? '';
  const copies = project.local_projects ?? [];
  const states = copies.map((copy) => localStates.get(copy.id ?? ''));
  const progress =
    importing || states.includes('creating')
      ? 'Importing…'
      : states.includes('installing')
        ? 'Installing…'
        : null;
  const canPush = project.role === 'owner' || project.role === 'edit';

  let first: ReactNode;
  if (progress) {
    first = (
      <Button
        variant="outline"
        loading
        loadingText={progress}
        className="min-w-[117px]"
      />
    );
  } else if (copies.length === 1) {
    first = (
      <Button
        variant="outline"
        className="min-w-[117px]"
        render={<Link to={`/projects/${copies[0]?.id}`} />}
      >
        Open project
      </Button>
    );
  } else if (copies.length > 1) {
    first = (
      <DropdownMenu>
        <DropdownMenuTrigger variant="outline" className="min-w-[117px]">
          Open project
        </DropdownMenuTrigger>
        <DropdownMenuPortal>
          <DropdownMenuContent align="start">
            {copies.map((copy) => (
              <DropdownMenuItem
                key={copy.id}
                onClick={() => navigate(`/projects/${copy.id}`)}
              >
                {copy.name}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenu>
    );
  } else {
    first = (
      <DisabledReason reason={unavailable}>
        <Button
          variant="outline"
          disabled={!!unavailable}
          onClick={() => onImport(project, 'import-install')}
        >
          Import and install
        </Button>
      </DisabledReason>
    );
  }

  return (
    <ButtonGroup aria-label={`Actions for ${name}`}>
      {first}
      <ButtonGroupSeparator />
      <DropdownMenu>
        <DropdownMenuTrigger
          variant="outline"
          render={<Button variant="outline" size="icon" />}
          aria-label={`More actions for ${name}`}
          disabled={!!unavailable || !!progress}
        >
          <ChevronDown aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuPortal keepMounted>
          <DropdownMenuContent align="end">
            {copies.length > 0 ? (
              <DropdownMenuItem onClick={() => onImport(project, 'copy')}>
                Import another copy
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem onClick={() => onImport(project, 'import')}>
                Import
              </DropdownMenuItem>
            )}
            {canPush && project.id ? (
              <ManageAccessMenuItem serverProjectId={project.id} />
            ) : null}
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenu>
    </ButtonGroup>
  );
}
