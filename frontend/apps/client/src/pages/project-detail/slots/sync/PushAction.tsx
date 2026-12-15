// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync).
// "Push to server" in the version toolbar, after "Create new version":
// the push of a version and the ones before it, the first push and its
// name dialog, a push of tag changes alone (a dashed tag on a version the
// server has), and the refused push that opens the tag dialog. Prototype:
// screens/c11-project-details-installed-selected (unpushed version),
// c15-in-sync-push--*, x42-tags-not-pushed-push--* (tag changes alone),
// c42 to c45 (first push), c53 (new versions on the server), c58 (tags
// differ), x43-delete-version-not-installed--selected (tooltip "Pushes
// this version and the one before it").
//
// It shows on a version that is not pushed, on any version of a project
// with no server link (the first push), and on a version the server has
// while a tag change waits to be pushed. Not on a version on the server
// only. A click checks the push first (POST /projects/{id}/push/check)
// and opens the dialog it needs, or pushes; while its push runs it reads
// "Pushing…". Disabled, with the reason, when the server is unavailable
// or the server project is gone or no longer shared.
import { Button } from '@nebi/ui/components/ui/button';
import { SquareArrowUp } from 'lucide-react';
import { isUnpushed, useSyncActions } from '@/features/sync/hooks';
import { useSyncState } from '@/features/sync/store';
import { linkProblem } from '@/features/sync/words';
import { useServerActions } from '@/hooks/useServerActions';
import { useProjectSync } from '@/hooks/useSync';
import { WithTooltip } from '../../ui';
import { useSlotProject, useSlotVersion } from '../data';

export function PushAction({
  projectId,
  versionId,
}: {
  projectId: string;
  versionId: string;
}) {
  const { linked, project } = useSlotProject(projectId);
  const { version, versions } = useSlotVersion(projectId, versionId);
  const sync = useProjectSync(projectId, linked).data;
  const server = useServerActions();
  const actions = useSyncActions(projectId);
  const step = useSyncState((s) => s.steps[projectId]);
  if (!version || version.sync_state === 'server_only') return null;

  const unpushed = isUnpushed(version);
  // A tag changed here on a version the server has (or removed) waits for
  // a push, of any version the server has: the push takes every one.
  const onServer = new Set(
    versions.filter((v) => v.sync_state === 'on_server').map((v) => v.id),
  );
  const tagChanges = (sync?.tags ?? []).some(
    (t) =>
      (t.state === 'changed_here' || t.state === 'conflict') &&
      (!t.version_id || onServer.has(t.version_id)),
  );
  if (linked && !unpushed && !tagChanges) return null;

  const pushingThis =
    actions.checking || (step?.kind === 'push' && step.versionId === versionId);
  const reason = !server.available
    ? server.reason
    : linked
      ? linkProblem(sync?.state ?? project?.sync_state)
      : undefined;
  const busy = !!step && !pushingThis;
  // The tooltip says what goes when more than this version does.
  const goes = unpushed
    ? versions.filter(isUnpushed).length -
      versions.filter(isUnpushed).findIndex((v) => v.id === versionId)
    : 0;
  const tip =
    reason ??
    (!linked
      ? undefined
      : !unpushed
        ? 'Pushes your tag changes'
        : goes > 1
          ? `Pushes this version and the ${goes - 1 === 1 ? 'one' : goes - 1} before it`
          : undefined);

  return (
    <WithTooltip disabled={!!reason} tip={tip}>
      <Button
        variant="secondary"
        size="sm"
        disabled={!!reason || busy}
        loading={pushingThis}
        loadingText="Pushing…"
        onClick={() => void actions.requestPush(versionId)}
        // The page tour's Push step.
        data-tour="push"
      >
        <SquareArrowUp aria-hidden="true" />
        Push to server
      </Button>
    </WithTooltip>
  );
}
