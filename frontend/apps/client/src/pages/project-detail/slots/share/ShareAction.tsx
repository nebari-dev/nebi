// SLOT of part 7 of https://github.com/nebari-dev/nebi/issues/742
// (Manage access from the client). The project header's "Share", after
// Pull and Unlink from server, before Delete project. Prototype:
// screens/x19-project-share-from-project-page (opens the share dialog of
// c46 to c49), and disabled with the tooltip "Push this project to the
// server to share it." on a project with no server link
// (x16-project-install-failed-sandbox).
//
// Until that part fills it, it is disabled: with the prototype's tooltip
// on a project with no server link.
import { Button } from '@nebi/ui/components/ui/button';
import { Share2 } from 'lucide-react';
import { WithTooltip } from '../../ui';
import { useSlotProject } from '../data';

export function ShareAction({ projectId }: { projectId: string }) {
  const { linked } = useSlotProject(projectId);
  return (
    <WithTooltip
      disabled
      tip={linked ? undefined : 'Push this project to the server to share it.'}
    >
      <Button variant="secondary" size="sm" disabled>
        <Share2 aria-hidden="true" />
        Share
      </Button>
    </WithTooltip>
  );
}
