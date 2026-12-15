// Part 7 of https://github.com/nebari-dev/nebi/issues/742 (Manage access
// from the client): the project header's "Share", after Pull and Unlink
// from server, before Delete project. Prototype:
// screens/x19-project-share-from-project-page (opens the share dialog of
// c46 to c49), and disabled with the tooltip "Push this project to the
// server to share it." on a project with no server link
// (x16-project-install-failed-sandbox).
//
// It is offered for a project linked to the connected server while the
// server can be reached; otherwise it is disabled with the reason
// (reason.ts).
import { Button } from '@nebi/ui/components/ui/button';
import { Share2 } from 'lucide-react';
import { useState } from 'react';
import { ManageAccessDialog } from '@/features/access/ManageAccessDialog';
import { useServerActions } from '@/hooks/useServerActions';
import { WithTooltip } from '../../ui';
import { useSlotProject } from '../data';
import { shareDisabledReason } from './reason';

export function ShareAction({ projectId }: { projectId: string }) {
  const { project } = useSlotProject(projectId);
  const server = useServerActions();
  const [open, setOpen] = useState(false);
  const reason = shareDisabledReason(project, server);
  return (
    <>
      <WithTooltip disabled={!!reason} tip={reason}>
        <Button
          variant="secondary"
          size="sm"
          disabled={!!reason}
          onClick={() => setOpen(true)}
          // The page tour's Share step, only while sharing is on offer.
          data-tour={reason ? undefined : 'share'}
        >
          <Share2 aria-hidden="true" />
          Share
        </Button>
      </WithTooltip>
      {project ? (
        <ManageAccessDialog
          target={{ local: projectId }}
          projectName={project.name ?? ''}
          open={open}
          onOpenChange={setOpen}
        />
      ) : null}
    </>
  );
}
