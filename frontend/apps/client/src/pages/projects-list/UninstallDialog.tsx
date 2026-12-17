// Uninstall from a row: the project page's "Uninstall this version?", as
// the prototype opens the same dialog from both places (screens/x02). The
// list's row carries the installed version without its author and origin,
// so they are read from GET /projects/{id}/versions/{version}: the card
// then names the author by the page's rule ("You" for a version made on
// this machine).
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { useState } from 'react';
import type { ProjectSummary } from '@/api/types';
import { useVersion } from '@/hooks/useVersions';
import { UninstallDialog } from '../project-detail/UninstallDialog';
import { installedVersion } from './listModel';

interface RowUninstallDialogProps {
  project: ProjectSummary;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onClosed: () => void;
}

export function RowUninstallDialog({
  project,
  open,
  onOpenChange,
  onClosed,
}: RowUninstallDialogProps) {
  const projectId = project.id ?? '';
  // The version and size when the dialog opened: the uninstall clears
  // them from the row as soon as it starts.
  const [installed] = useState(() => installedVersion(project));
  const [size] = useState(() => formatBytes(project.size_bytes));
  const detail = useVersion(projectId, installed?.id ?? '');
  const version = installed?.id
    ? { ...installed, ...detail.data, id: installed.id }
    : null;
  return (
    <UninstallDialog
      projectId={projectId}
      version={version}
      size={size}
      open={open}
      onOpenChange={onOpenChange}
      onClosed={onClosed}
    />
  );
}
