// "Uninstall this version?", opened by Uninstall in a row, as the
// prototype has it (the same dialog as on the project page): how much it
// frees, the installed version's row, what stays, Cancel and Uninstall.
// A refusal of POST /projects/{id}/uninstall shows in the dialog.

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
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { shortId } from '@nebi/ui/lib/version-name';
import { TriangleAlert } from 'lucide-react';
import type { ProjectSummary, VersionBrief } from '@/api/types';
import { useVersion } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { formatWhen } from './format';
import { useUninstallFromList } from './hooks';
import { versionText } from './listModel';

interface UninstallDialogProps {
  project: ProjectSummary;
  onClose: () => void;
}

export function UninstallDialog({ project, onClose }: UninstallDialogProps) {
  const uninstall = useUninstallFromList(project);
  const size = formatBytes(project.size_bytes);
  const installed = project.installed_version?.id
    ? project.installed_version
    : null;
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="max-w-[520px]">
        <DialogHeader>
          <DialogTitle>Uninstall this version?</DialogTitle>
          {size ? (
            <DialogDescription>Frees {size} on this machine.</DialogDescription>
          ) : null}
        </DialogHeader>
        {installed ? (
          <VersionRow projectId={project.id ?? ''} version={installed} />
        ) : null}
        <p className="text-foreground text-sm">
          The environment is removed from disk. The project and all its versions
          stay, and Nebi remembers this version so you can install it again.
        </p>
        {uninstall.isError ? (
          <Banner
            variant="destructive"
            icon={<TriangleAlert aria-hidden="true" />}
            title="Couldn’t uninstall"
            description={errorText(uninstall.error)}
          />
        ) : null}
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Cancel
          </DialogClose>
          <Button
            loading={uninstall.isPending}
            onClick={() =>
              uninstall.mutate(undefined, { onSuccess: () => onClose() })
            }
          >
            Uninstall
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * The version as the prototype's dialogs list it: the description, who
 * made it and when, and the short ID in code font. Who made it is read
 * from GET /projects/{id}/versions/{version}; the list does not carry it.
 */
function VersionRow({
  projectId,
  version,
}: {
  projectId: string;
  version: VersionBrief;
}) {
  const detail = useVersion(projectId, version.id ?? '');
  const author = detail.data?.author;
  const when = formatWhen(version.created_at);
  return (
    <ul className="divide-y divide-border rounded-md border border-border">
      <li className="flex items-center gap-3 px-3 py-2.5">
        <span className="min-w-0 flex-1 truncate font-medium text-foreground text-sm">
          {versionText(version)}
        </span>
        <span className="shrink-0 text-muted-foreground text-xs">
          {[author, when].filter(Boolean).join(' · ')}
        </span>
        {/* text-xs! wins over the 14px of packages/ui's unlayered code rule. */}
        <code className="shrink-0 font-mono text-muted-foreground text-xs!">
          {shortId(version.id ?? '')}
        </code>
      </li>
    </ul>
  );
}
