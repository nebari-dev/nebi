// SLOT of part 9 of https://github.com/nebari-dev/nebi/issues/740
// (compare). "Compare" in the version toolbar, after "Push to server":
// opens /projects/:id/compare from this version, which is then the base,
// compared to the installed version or the server's latest. Prototype:
// screens/c11-project-details-installed-selected, x25-compare-from-toolbar-v5
// (from another version), and disabled with "There’s only one version."
// on a project with one version (x16-project-install-failed-sandbox).
// Compare is the only toolbar action of a version on the server only: its
// files are read from this machine's copy of the server's line.
import { Button } from '@nebi/ui/components/ui/button';
import { GitCompareArrows } from 'lucide-react';
import { useNavigate } from 'react-router-dom';
import { compareUrl } from '../../../compare/url';
import { WithTooltip } from '../../ui';
import { useSlotVersion } from '../data';

export function CompareAction({
  projectId,
  versionId,
}: {
  projectId: string;
  versionId: string;
}) {
  const navigate = useNavigate();
  const { versions } = useSlotVersion(projectId, versionId);
  const only = versions.length <= 1;
  return (
    <WithTooltip
      disabled={only}
      tip={only ? 'There’s only one version.' : undefined}
    >
      <Button
        variant="secondary"
        size="sm"
        disabled={only}
        data-tour="compare"
        onClick={() => navigate(compareUrl(projectId, { from: versionId }))}
      >
        <GitCompareArrows aria-hidden="true" />
        Compare
      </Button>
    </WithTooltip>
  );
}
