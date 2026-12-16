import { shortId } from '@nebi/ui/lib/version-name';
import type { Version } from '@/api/types';
import { useMyServerUserId } from '@/hooks/useServer';
import { rowDate } from '@/lib/dates';
import { isYours } from './model';

/** What a version card shows: the fields of the API's version it reads. */
export type CardVersion = Pick<
  Version,
  | 'description'
  | 'created_at'
  | 'author'
  | 'pushed_by'
  | 'pushed_by_id'
  | 'origin'
> & { id: string };

/**
 * A version as the confirmation dialogs show it (screens/c21, c59, x43,
 * x02): a bordered line with the description on the left and "You · 15
 * Dec" and the short ID on the right.
 */
export function VersionCard({ version }: { version: CardVersion }) {
  const me = useMyServerUserId();
  const who = isYours(version, me)
    ? 'You'
    : version.author || version.pushed_by;
  return (
    <div className="flex min-w-0 items-center gap-3 rounded-md border border-border-strong px-3 py-2.5">
      <span className="min-w-0 flex-1 truncate text-foreground text-sm">
        {version.description}
      </span>
      <span className="shrink-0 text-muted-foreground-strong text-xs">
        {[who, rowDate(version.created_at)].filter(Boolean).join(' · ')}
      </span>
      <code className="shrink-0 font-mono text-muted-foreground text-xs">
        {shortId(version.id)}
      </code>
    </div>
  );
}
