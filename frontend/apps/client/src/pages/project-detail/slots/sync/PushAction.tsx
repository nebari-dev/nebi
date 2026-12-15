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
// Until part 8 fills it, it shows disabled where the prototype shows it:
// on a version that is not pushed, and on any version of a project with no
// server link (the first push). Not on a version the server has, nor on
// one that is on the server only.
import { Button } from '@nebi/ui/components/ui/button';
import { SquareArrowUp } from 'lucide-react';
import { isUnpushed } from '../../model';
import { useSlotProject, useSlotVersion } from '../data';

export function PushAction({
  projectId,
  versionId,
}: {
  projectId: string;
  versionId: string;
}) {
  const { linked } = useSlotProject(projectId);
  const { version } = useSlotVersion(projectId, versionId);
  if (!version) return null;
  if (linked && !isUnpushed(version)) return null;
  return (
    <Button variant="secondary" size="sm" disabled>
      <SquareArrowUp aria-hidden="true" />
      Push to server
    </Button>
  );
}
