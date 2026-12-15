// Where a version is published, as the prototype shows it: the "Published"
// badge (in a version's row of the rail and next to its title) and
// "Published to <reference>" in the line under its title. A version is
// published when it has a publication here that is published, or a
// publication record on the server (answer 2 of
// https://github.com/nebari-dev/nebi/issues/739: registries show only on a
// version, as the Published badge).
import { PublishedBadge } from '@nebi/ui/components/state-badges';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { PackageCheck } from 'lucide-react';
import { usePublishedReferences } from './hooks';

/** "Published", or nothing when the version is not published anywhere. */
export function VersionPublishedBadge(props: {
  projectId: string;
  versionId: string;
}) {
  const refs = usePublishedReferences(props);
  return refs.length > 0 ? <PublishedBadge /> : null;
}

/**
 * "· Published to ghcr.io/example-org/project_1:stable" in the line under
 * a version's title, or "· Published to 2 registries" with the references
 * in a tooltip. It brings its own separator, so it renders nothing at all
 * for a version that is not published.
 */
export function PublishedTo(props: { projectId: string; versionId: string }) {
  const refs = usePublishedReferences(props);
  if (refs.length === 0) return null;
  return (
    <>
      <span className="text-muted-foreground" aria-hidden="true">
        ·
      </span>
      {refs.length === 1 ? (
        <span className="flex items-center gap-1.5">
          <PackageCheck className="size-3.5" aria-hidden="true" />
          Published to {refs[0]}
        </span>
      ) : (
        <Tooltip>
          <TooltipTrigger
            render={
              <span
                // biome-ignore lint/a11y/noNoninteractiveTabindex: the tooltip lists the references, and a keyboard user reaches it by focus, as in the prototype.
                tabIndex={0}
                className="flex items-center gap-1.5 underline decoration-dotted underline-offset-4"
              />
            }
          >
            <PackageCheck className="size-3.5" aria-hidden="true" />
            Published to {refs.length} registries
          </TooltipTrigger>
          <TooltipContent>{refs.join(', ')}</TooltipContent>
        </Tooltip>
      )}
    </>
  );
}
