// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync).
// The project header's "Pull", first of the header actions (answer 10 of
// https://github.com/nebari-dev/nebi/issues/739). Prototype:
// screens/c11-project-details-installed-selected, x18-project-pull--*, and
// disabled with its tooltip in c52-versions-split-banner.
//
// Until part 8 fills it, a linked project shows it disabled; a project
// with no server link shows nothing (screens/x16-project-install-failed-sandbox).
import { Button } from '@nebi/ui/components/ui/button';
import { Download } from 'lucide-react';
import { useSlotProject } from '../data';

export function PullAction({ projectId }: { projectId: string }) {
  const { linked } = useSlotProject(projectId);
  if (!linked) return null;
  return (
    <Button variant="secondary" size="sm" disabled>
      <Download aria-hidden="true" />
      Pull
    </Button>
  );
}
