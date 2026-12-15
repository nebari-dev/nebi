import { ShareDialog as ShareDialogView } from '@nebi/ui/components/sharing/ShareDialog';
import { useEffect, useRef, useState } from 'react';
import { isProjectGone, refusalMessage } from '@/api/errors';
import type { Project } from '@/api/projects';
import { useCurrentUser } from '@/auth/useCurrentUser';
import {
  shareEntries,
  useAccess,
  useAccessWrites,
  useSubjectSearch,
} from '@/hooks/useAccess';

export interface ShareDialogProps {
  /** The project whose access the dialog shows and changes. */
  project: Project;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}

/**
 * The share dialog of a project on the server, opened by "Share" and by
 * "Manage access" in a row of the project list: the shared dialog of
 * packages/ui, driven by the access endpoints
 * (https://github.com/nebari-dev/nebi/issues/742, part 6). Owners and
 * admins (`role` is `owner` for an admin) change access; anyone else sees
 * it read-only and may remove their own share. When the project is deleted
 * or no longer shared with the caller, the dialog closes and its row leaves
 * the list.
 */
export function ShareDialog({ project, open, onOpenChange }: ShareDialogProps) {
  const me = useCurrentUser();
  const access = useAccess(project.id, open);
  const [typed, setTyped] = useState('');
  const search = useSubjectSearch(typed);
  const writes = useAccessWrites({
    project,
    viewerId: me.data?.id,
    close: () => onOpenChange(false),
  });

  // Opened on a project that is gone for the caller: close, and drop its row.
  const goneOnOpen = access.isError && isProjectGone(access.error);
  const { gone } = writes;
  const handled = useRef(false);
  useEffect(() => {
    if (!goneOnOpen || handled.current) return;
    handled.current = true;
    gone(access.error);
  }, [goneOnOpen, gone, access.error]);

  const loadError =
    access.isError && !goneOnOpen ? refusalMessage(access.error) : null;

  return (
    <ShareDialogView
      open={open}
      onOpenChange={onOpenChange}
      projectName={project.name}
      shares={shareEntries(access.data)}
      loadError={loadError}
      onRetry={() => void access.refetch()}
      canManage={(access.data?.role ?? project.role) === 'owner'}
      viewerId={me.data?.id}
      onSearchChange={setTyped}
      search={search}
      onGive={writes.give}
      onChangeRole={writes.change}
      onRemove={writes.remove}
    />
  );
}
