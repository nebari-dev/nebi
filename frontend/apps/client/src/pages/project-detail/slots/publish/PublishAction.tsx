// SLOT of part 6 of https://github.com/nebari-dev/nebi/issues/740
// (registries and publishing). "Publish" in the version toolbar, after
// "Compare" and before the delete button: opens the publish dialog with
// its per-registry results and unpublish. Prototype:
// screens/c11-project-details-installed-selected, c19-publish--* (the
// dialog, a registry switched on, saved), x61-publish-unpublish--*,
// x62-publish-edit-reference.
//
// Not shown on a version that is on the server only (a publish needs the
// version here, version_server_only). Until part 6 fills it, disabled.
import { Button } from '@nebi/ui/components/ui/button';
import { Upload } from 'lucide-react';
import { useSlotVersion } from '../data';

export function PublishAction({
  projectId,
  versionId,
}: {
  projectId: string;
  versionId: string;
}) {
  const { version } = useSlotVersion(projectId, versionId);
  if (!version || version.sync_state === 'server_only') return null;
  return (
    <Button variant="secondary" size="sm" disabled>
      <Upload aria-hidden="true" />
      Publish
    </Button>
  );
}
