// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync).
// The project header's "Pull", first of the header actions (answer 10 of
// https://github.com/nebari-dev/nebi/issues/739). Prototype:
// screens/c11-project-details-installed-selected, x18-project-pull--*, and
// disabled with its tooltip in c52-versions-split-banner.
//
// One Pull brings every version the server has that this machine lacks;
// nothing is installed. It reads the server first, so its toast says what
// came; a tag that changed here and on the server opens "Tags differ from
// the server" with "Use the server's" selected. It is disabled, with the
// reason, while the versions split from the server's, when the server
// project is gone or no longer shared, and when the server is
// unavailable. A project with no server link has no Pull.
//
// The sync dialogs and the steps that follow a sync job are mounted here,
// as the header is on the page for every project.
import { Button } from '@nebi/ui/components/ui/button';
import { Download } from 'lucide-react';
import { useSyncActions } from '@/features/sync/hooks';
import { SyncController } from '@/features/sync/SyncController';
import { linkProblem } from '@/features/sync/words';
import { useServerActions } from '@/hooks/useServerActions';
import { useProjectSync } from '@/hooks/useSync';
import { WithTooltip } from '../../ui';
import { useSlotProject } from '../data';

const DIVERGED =
  'Nothing is pulled while your versions differ from the server. Choose what to do with them first.';

export function PullAction({ projectId }: { projectId: string }) {
  const { linked } = useSlotProject(projectId);
  return (
    <>
      <SyncController projectId={projectId} />
      {linked ? <PullButton projectId={projectId} /> : null}
    </>
  );
}

function PullButton({ projectId }: { projectId: string }) {
  const { project } = useSlotProject(projectId);
  const server = useServerActions();
  const sync = useProjectSync(projectId).data;
  const actions = useSyncActions(projectId);
  const state = sync?.state ?? project?.sync_state;
  const reason = !server.available
    ? server.reason
    : state === 'diverged'
      ? DIVERGED
      : linkProblem(state);
  return (
    <WithTooltip disabled={!!reason} tip={reason}>
      <Button
        variant="secondary"
        size="sm"
        disabled={!!reason}
        loading={actions.refreshing}
        loadingText="Pull"
        onClick={() => void actions.requestPull()}
      >
        <Download aria-hidden="true" />
        Pull
      </Button>
    </WithTooltip>
  );
}
