// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync).
// The banners of the versions rail, between the "Versions" heading and
// "Search versions": "New versions on the server" with Choose
// (screens/c52-versions-split-banner, x21-project-churn-model,
// c51-sync-pricing-model-diverged-many--page), "Tags differ from the
// server" with Choose (c56-tags-differ--page, c57-tags-differ-many--page),
// and the gone and denied states of the link. Choose opens the sync
// dialogs (c53, x40, x41, c56--dialog, c57--dialog).
//
// The prototype draws no banner for a server project that was deleted or
// is no longer shared; its projects list says it in the "Needs attention"
// tooltip. Here the rail says the same in a warning banner, whose Details
// opens the link's details (where it can be unlinked). The tag banner
// stays after "Keep mine" until a push or a pull ends the conflict
// (assumption 48 of https://github.com/nebari-dev/nebi/issues/740).
import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import { TriangleAlert } from 'lucide-react';
import { useSyncState } from '@/features/sync/store';
import { useProjectSync } from '@/hooks/useSync';
import { useSlotProject } from '../data';

function Choose({ onClick, label }: { onClick: () => void; label?: string }) {
  return (
    <Button variant="outline" size="xs" onClick={onClick}>
      {label ?? 'Choose'}
    </Button>
  );
}

export function RailBanners({ projectId }: { projectId: string }) {
  const { linked, project } = useSlotProject(projectId);
  const sync = useProjectSync(projectId, linked).data;
  const open = useSyncState((s) => s.openDialog);
  if (!linked || !sync) return null;
  const name =
    sync.link?.server_project_name ??
    project?.server_links?.find((l) => l.active)?.server_project_name ??
    project?.name ??
    '';
  const status =
    sync.state === 'gone' || sync.state === 'denied'
      ? sync.state
      : sync.link?.status;
  const conflicts = (sync.tags ?? []).filter((t) => t.state === 'conflict');
  const icon = <TriangleAlert aria-hidden="true" />;
  const details = (
    <Choose label="Details" onClick={() => open(projectId, { kind: 'link' })} />
  );
  return (
    <>
      {status === 'gone' ? (
        <Banner
          variant="warning"
          icon={icon}
          title="Deleted on the server"
          description={`${name} was deleted on the server. Versions on this machine are kept.`}
          action={details}
        />
      ) : status === 'denied' ? (
        <Banner
          variant="warning"
          icon={icon}
          title="Access removed"
          description={`You no longer have access to ${name} on the server. Versions on this machine are kept.`}
          action={details}
        />
      ) : null}
      {sync.state === 'diverged' ? (
        <Banner
          variant="warning"
          icon={icon}
          title="New versions on the server"
          description="Choose what to do with your unpushed versions before pushing them."
          action={
            <Choose
              onClick={() =>
                open(projectId, {
                  kind: 'versions',
                  missing: sync.missing ?? [],
                })
              }
            />
          }
        />
      ) : null}
      {conflicts.length ? (
        <Banner
          variant="warning"
          icon={icon}
          title="Tags differ from the server"
          description="Choose which tags to keep."
          action={
            <Choose
              onClick={() =>
                open(projectId, {
                  kind: 'tags',
                  mode: 'banner',
                  tags: conflicts,
                })
              }
            />
          }
        />
      ) : null}
    </>
  );
}
