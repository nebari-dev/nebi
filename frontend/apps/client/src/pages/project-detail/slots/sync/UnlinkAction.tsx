// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync:
// link details). The project header's "Unlink from server", after Pull.
// Prototype: screens/c40-project-page-unlink-from-server and
// c41-unlink-confirm--dialog / --confirmed.
//
// It opens "Unlink <project> from the server?" for the link to the
// connected server; once unlinked, Pull and Unlink from server leave the
// header and the versions lose their sync markers. Unlinking is a change
// on this machine only, so it needs no server. A project with no server
// link shows nothing.
import { Button } from '@nebi/ui/components/ui/button';
import { Unlink } from 'lucide-react';
import { useState } from 'react';
import { hostOf } from '@/features/server-import/format';
import { UnlinkFromServerDialog } from '@/features/server-import/UnlinkFromServerDialog';
import { useSlotProject } from '../data';

export function UnlinkAction({ projectId }: { projectId: string }) {
  const { linked, project } = useSlotProject(projectId);
  const [open, setOpen] = useState(false);
  const link = project?.server_links?.find((l) => l.active);
  if (!linked || !link) return null;
  return (
    <>
      <Button variant="secondary" size="sm" onClick={() => setOpen(true)}>
        <Unlink aria-hidden="true" />
        Unlink from server
      </Button>
      <UnlinkFromServerDialog
        projectId={projectId}
        projectName={project?.name ?? ''}
        linkId={link.id ?? ''}
        host={hostOf(link.server_url)}
        open={open}
        onOpenChange={setOpen}
      />
    </>
  );
}
