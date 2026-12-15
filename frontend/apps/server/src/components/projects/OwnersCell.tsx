import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import type { Subject } from '@/api/projects';
import { OWNERS_SHOWN, ownerLabel } from '@/lib/projectList';

/**
 * The owners of a project, users first, then groups, as the server orders
 * them: the first two by name, and "+N" for the others, whose names its
 * tooltip lists, as in the prototype.
 */
export function OwnersCell({
  owners,
  callerId,
}: {
  owners: Subject[];
  callerId: string | undefined;
}) {
  const labels = owners.map((owner) => ownerLabel(owner, callerId));
  const shown = labels.slice(0, OWNERS_SHOWN);
  const rest = labels.slice(OWNERS_SHOWN);
  return (
    <span className="text-foreground text-sm">
      {shown.join(', ')}
      {rest.length > 0 ? (
        <>
          {' '}
          <Tooltip>
            <TooltipTrigger className="cursor-default rounded-sm underline underline-offset-2 outline-none focus-visible:ring-2 focus-visible:ring-ring">
              +{rest.length}
            </TooltipTrigger>
            <TooltipContent className="max-w-80">
              {rest.join(', ')}
            </TooltipContent>
          </Tooltip>
        </>
      ) : null}
    </span>
  );
}
