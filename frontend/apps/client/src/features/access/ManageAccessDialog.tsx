// Manage access from the client (https://github.com/nebari-dev/nebi/issues/742,
// part 7): the shared share dialog of packages/ui, driven through the
// client API, for a local project linked to the connected server or for a
// server project. The project page's "Share" and the Server page's
// "Manage access" open it. Prototype: screens/c46-share-dialog to
// c49-share-toasts-undo and x19-project-share-from-project-page.
import { ShareDialog } from '@nebi/ui/components/sharing/ShareDialog';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import type { AccessTarget } from '@/api/access';
import { accessKeys } from '@/hooks/useAccess';
import { useServerStatus } from '@/hooks/useServer';
import { errorText } from '@/lib/errors';
import {
  shareEntries,
  useAccessWrites,
  useProjectAccess,
  useSubjectSearch,
  viewerIdOf,
} from './hooks';

export interface ManageAccessDialogProps {
  /** The local project (linked to the connected server) or the server project. */
  target: AccessTarget;
  /** The project's name, for "Share <name>" and the toasts. */
  projectName: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/**
 * Who has access to the project, as the server answers it now. Owners and
 * server admins (`can_manage`) give, change and remove access; anyone else
 * sees the list read-only and may remove only their own share. The server
 * checks every write: a refusal shows in the error map's words where it
 * happened, and the list is read again.
 */
export function ManageAccessDialog({
  target,
  projectName,
  open,
  onOpenChange,
}: ManageAccessDialogProps) {
  const queryClient = useQueryClient();
  const access = useProjectAccess(target, open);
  const { data: status } = useServerStatus();
  const [typed, setTyped] = useState('');
  const search = useSubjectSearch(typed);
  const shares = shareEntries(access.data);
  const viewerId = viewerIdOf(shares, status?.connection?.username);
  const changeOpen = (next: boolean) => {
    if (!next) {
      setTyped('');
      // Each opening asks the server again; nothing is kept.
      queryClient.removeQueries({ queryKey: accessKeys.target(target) });
    }
    onOpenChange(next);
  };
  const writes = useAccessWrites({
    target,
    projectName,
    viewerId,
    close: () => changeOpen(false),
  });

  // A failed read that is not refetching shows its reason; while it reads
  // again the list keeps what it had, or the loading rows.
  const loadError =
    access.isError && !access.isFetching ? errorText(access.error) : null;
  // Only what the server answered: nothing is offered before it has.
  const canManage = access.data?.can_manage === true && !access.isError;

  // The field to add someone appears once the server says the caller may
  // manage, after the dialog has opened and put focus on its first control:
  // focus moves to the field then, as the prototype opens with it focused,
  // unless the user has already moved it to a field of their own.
  const focused = useRef(false);
  useEffect(() => {
    if (!open) {
      focused.current = false;
      return;
    }
    if (!canManage || focused.current) return;
    const frame = window.requestAnimationFrame(() => {
      focused.current = true;
      const field = document.querySelector<HTMLInputElement>(
        '[role="dialog"] input[aria-label="Add people or groups"]',
      );
      const active = document.activeElement;
      if (field && !(active instanceof HTMLInputElement)) field.focus();
    });
    return () => window.cancelAnimationFrame(frame);
  }, [open, canManage]);

  return (
    <ShareDialog
      open={open}
      onOpenChange={changeOpen}
      projectName={projectName}
      shares={access.isError ? undefined : shares}
      loadError={loadError}
      onRetry={() => void access.refetch()}
      canManage={canManage}
      viewerId={viewerId}
      onSearchChange={setTyped}
      search={search}
      onGive={writes.give}
      onChangeRole={writes.change}
      onRemove={writes.remove}
    />
  );
}
