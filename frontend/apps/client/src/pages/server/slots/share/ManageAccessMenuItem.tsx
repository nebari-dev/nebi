// Part 7 of https://github.com/nebari-dev/nebi/issues/742 (Manage access
// from the client): "Manage access" in the row menu of the server project
// list, which opens the share dialog for the server project, imported here
// or not. The Server page renders it for a project the user can push to
// (Owner or Can edit), as the prototype does (screens/x26 and x27; x28 has
// none for Can view). A Can edit user sees the list read-only and may
// remove their own access: the server says who can manage.
//
// The row menu is mounted with keepMounted, so the dialog rendered here
// keeps its state when the menu closes after the item is chosen.
import { DropdownMenuItem } from '@nebi/ui/components/ui/dropdown-menu';
import { useQueryClient } from '@tanstack/react-query';
import { useRef, useState } from 'react';
import type { ServerProjectList } from '@/api/serverProjects';
import { ManageAccessDialog } from '@/features/access/ManageAccessDialog';
import { useServerActions } from '@/hooks/useServerActions';
import {
  cachedServerProjects,
  serverProjectKeys,
} from '@/hooks/useServerProjects';

/** The server project's name, from the list the row was drawn from. */
function useServerProjectName(serverProjectId: string): string {
  const queryClient = useQueryClient();
  const lists = queryClient.getQueriesData<
    ServerProjectList | { pages: ServerProjectList[] }
  >({ queryKey: serverProjectKeys.all });
  for (const [, list] of lists) {
    const found = cachedServerProjects(list).find(
      (p) => p.id === serverProjectId,
    );
    if (found?.name) return found.name;
  }
  return '';
}

export function ManageAccessMenuItem({
  serverProjectId,
}: {
  serverProjectId: string;
}) {
  const [open, setOpen] = useState(false);
  const server = useServerActions();
  const name = useServerProjectName(serverProjectId);
  // The row menu's trigger, which opened the menu: focus goes back to it
  // when the dialog closes, as the item that opened the dialog is hidden
  // with its menu by then.
  const trigger = useRef<HTMLElement | null>(null);
  return (
    <>
      <DropdownMenuItem
        disabled={!server.available}
        onClick={(event) => {
          const menu = event.currentTarget.closest('[role="menu"]');
          const id = menu?.getAttribute('aria-labelledby');
          trigger.current = id ? document.getElementById(id) : null;
          setOpen(true);
        }}
      >
        Manage access
      </DropdownMenuItem>
      <ManageAccessDialog
        target={{ server: serverProjectId }}
        projectName={name}
        open={open}
        onOpenChange={(next) => {
          setOpen(next);
          if (!next) {
            const back = trigger.current;
            window.requestAnimationFrame(() => back?.focus());
          }
        }}
      />
    </>
  );
}
