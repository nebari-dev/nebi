// SLOT of part 8 of https://github.com/nebari-dev/nebi/issues/740 (sync:
// link details). The project header's "Unlink from server", after Pull.
// Prototype: screens/c40-project-page-unlink-from-server and
// c41-unlink-confirm--dialog / --confirmed.
//
// Until part 8 fills it, a linked project shows it disabled; a project
// with no server link shows nothing.
import { Button } from '@nebi/ui/components/ui/button';
import { Unlink } from 'lucide-react';
import { useSlotProject } from '../data';

export function UnlinkAction({ projectId }: { projectId: string }) {
  const { linked } = useSlotProject(projectId);
  if (!linked) return null;
  return (
    <Button variant="secondary" size="sm" disabled>
      <Unlink aria-hidden="true" />
      Unlink from server
    </Button>
  );
}
