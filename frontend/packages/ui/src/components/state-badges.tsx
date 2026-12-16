// The state badges of the client prototype
// (https://nebi-client-prototype.vercel.app/), presentational only: props
// in, no API call and no store. Their looks are the prototype's: see
// DESIGN-TOKENS "Badges" and the captures of the projects list, the
// version rail and the jobs list.
import { Badge } from '@nebi/ui/components/ui/badge';
import { Spinner } from '@nebi/ui/components/ui/spinner';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { JOB_STATUS_LABELS, type JobStatus } from '@nebi/ui/lib/job-status';
import { cn } from '@nebi/ui/lib/utils';
import {
  Check,
  Laptop,
  PackageCheck,
  Server,
  TriangleAlert,
} from 'lucide-react';
import type { ComponentProps, ReactNode } from 'react';

type BadgeRender = ComponentProps<typeof Badge>['render'];

/** "Installed": the version on disk. Success colours with a check. */
export function InstalledBadge({ className }: { className?: string }) {
  return (
    <Badge
      className={cn(
        'border-transparent bg-success text-success-foreground',
        className,
      )}
    >
      <Check aria-hidden="true" />
      Installed
    </Badge>
  );
}

/** "Installing": an install of the version runs. Info colours, a spinner. */
export function InstallingBadge({ className }: { className?: string }) {
  return (
    <Badge
      className={cn(
        'border-transparent bg-info px-1.5 text-info-foreground',
        className,
      )}
    >
      <Spinner size="xs" className="size-3" label="Installing" />
      Installing
    </Badge>
  );
}

/** "Published": the version has a publication in a registry. */
export function PublishedBadge({ className }: { className?: string }) {
  return (
    <Badge variant="secondary" className={className}>
      <PackageCheck aria-hidden="true" />
      Published
    </Badge>
  );
}

/**
 * "Install failed": the last install of the project failed. Pass render
 * (a link to the job) to make it a link, as the projects list does.
 */
export function InstallFailedBadge({
  render,
  className,
}: {
  render?: BadgeRender;
  className?: string;
}) {
  return (
    <Badge variant="destructive" render={render} className={className}>
      <TriangleAlert aria-hidden="true" />
      Install failed
    </Badge>
  );
}

/**
 * "Needs attention" in the Server status column: a hollow warning dot and
 * the words, with why in a tooltip (answer 2 of
 * https://github.com/nebari-dev/nebi/issues/739).
 */
export function NeedsAttention({ reason }: { reason: ReactNode }) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            // biome-ignore lint/a11y/noNoninteractiveTabindex: the tooltip says why, and a keyboard user reaches it by focus, as in the prototype.
            tabIndex={0}
            className="inline-flex items-center gap-2 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring"
          />
        }
      >
        <span
          className="size-2 shrink-0 rounded-full border border-warning-foreground bg-warning"
          aria-hidden="true"
        />
        Needs attention
      </TooltipTrigger>
      <TooltipContent side="bottom">{reason}</TooltipContent>
    </Tooltip>
  );
}

interface TagBadgeProps {
  /** The tag's name, such as "stable". */
  name: string;
  /**
   * Set for a tag change that waits for a push, or a tag that differs
   * from the server: the tag is dashed and this is its tooltip, such as
   * Not pushed. On the server, prod is on “…” (91d4a2c).
   */
  pending?: ReactNode;
  className?: string;
}

/** A tag of a version: outline, and dashed while a change of it waits. */
export function TagBadge({ name, pending, className }: TagBadgeProps) {
  if (!pending) {
    return (
      <Badge variant="outline" className={className}>
        <span className="truncate">{name}</span>
      </Badge>
    );
  }
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            variant="outline"
            tabIndex={0}
            className={cn('border-dashed border-muted-foreground', className)}
          />
        }
      >
        <span className="truncate">{name}</span>
        <span className="sr-only"> (differs from the server)</span>
      </TooltipTrigger>
      <TooltipContent className="max-w-80">{pending}</TooltipContent>
    </Tooltip>
  );
}

const jobStatusClassNames: Record<JobStatus, string> = {
  pending: '',
  running: 'border-transparent bg-info text-info-foreground',
  completed: 'border-transparent bg-success text-success-foreground',
  failed: '',
  // The stronger muted text: the plain one is under 4.5:1 on bg-muted.
  cancelled: 'border-transparent bg-muted text-muted-foreground-strong',
};

/** A job's status badge: Queued, Running, Succeeded, Failed, Cancelled. */
export function JobStatusBadge({
  status,
  className,
}: {
  status: JobStatus;
  className?: string;
}) {
  return (
    <Badge
      variant={
        status === 'pending'
          ? 'outline'
          : status === 'failed'
            ? 'destructive'
            : 'default'
      }
      className={cn(jobStatusClassNames[status], className)}
    >
      {JOB_STATUS_LABELS[status]}
    </Badge>
  );
}

/** Where a version is, relative to the server. */
export type SyncMarkerKind =
  | 'not-pushed'
  | 'cannot-push-yet'
  | 'server-only'
  | 'on-server';

const syncMarkers: Record<
  SyncMarkerKind,
  { text: string; Icon: typeof Laptop }
> = {
  'not-pushed': { text: 'Not pushed', Icon: Laptop },
  'cannot-push-yet': { text: 'Can’t push yet', Icon: Laptop },
  'server-only': { text: 'Not downloaded', Icon: Server },
  'on-server': { text: 'On the server', Icon: Server },
};

/** The sync marker of a version: "Not pushed", "On the server" and so on. */
export function SyncMarker({
  kind,
  className,
}: {
  kind: SyncMarkerKind;
  className?: string;
}) {
  const { text, Icon } = syncMarkers[kind];
  return (
    <span
      data-slot="sync-marker"
      className={cn('flex items-center gap-1.5', className)}
    >
      <Icon className="size-3.5" aria-hidden="true" />
      {text}
    </span>
  );
}
