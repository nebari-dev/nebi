// SLOT of part 9 of https://github.com/nebari-dev/nebi/issues/740
// (compare). "Compare" in the version toolbar, after "Push to server":
// opens /projects/:id/compare with this version. Prototype:
// screens/c11-project-details-installed-selected, x25-compare-from-toolbar-v5
// (from another version), and disabled with "There’s only one version."
// on a project with one version (x16-project-install-failed-sandbox).
// Compare is the only toolbar action of a version on the server only.
//
// Until part 9 fills it, it is disabled, with the prototype's tooltip when
// the project has one version.
import { Button } from '@nebi/ui/components/ui/button';
import { GitCompareArrows } from 'lucide-react';
import { WithTooltip } from '../../ui';
import { useSlotVersion } from '../data';

export function CompareAction({
  projectId,
  versionId,
}: {
  projectId: string;
  versionId: string;
}) {
  const { versions } = useSlotVersion(projectId, versionId);
  return (
    <WithTooltip
      disabled
      tip={versions.length <= 1 ? 'There’s only one version.' : undefined}
    >
      <Button variant="secondary" size="sm" disabled>
        <GitCompareArrows aria-hidden="true" />
        Compare
      </Button>
    </WithTooltip>
  );
}
