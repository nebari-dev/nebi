// A short list of versions in a sync dialog, as the prototype draws it
// (screens/c53, c51--dialog): a small heading with a link on its right,
// then rows in a bordered box that scrolls past three rows, each with the
// description, who and when, and the short ID.
import { shortId } from '@nebi/ui/lib/version-name';
import type { ReactNode } from 'react';
import { rowDate } from '@/pages/project-detail/model';

export interface ListedVersion {
  id: string;
  description?: string | null;
  /** Who: the author, or who pushed it. */
  who?: string | null;
  /** When it was made. */
  at?: string | null;
}

export function VersionList({
  heading,
  link,
  versions,
}: {
  heading: string;
  link?: ReactNode;
  versions: ListedVersion[];
}) {
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex items-center justify-between gap-2 text-xs">
        <span className="font-medium text-muted-foreground">{heading}</span>
        {link}
      </div>
      <ul
        aria-label={heading}
        // biome-ignore lint/a11y/noNoninteractiveTabindex: the list scrolls, and must be reachable by keyboard.
        tabIndex={0}
        className="max-h-[146px] divide-y divide-border overflow-y-auto rounded-md border border-border outline-none focus-visible:ring-2 focus-visible:ring-ring"
      >
        {versions.map((v) => (
          <li key={v.id} className="flex items-center gap-3 px-3 py-2.5">
            <span className="min-w-0 flex-1 truncate font-medium text-foreground text-sm">
              {(v.description ?? '').trim()}
            </span>
            <span className="shrink-0 text-muted-foreground text-xs">
              {[v.who, rowDate(v.at ?? undefined)].filter(Boolean).join(' · ')}
            </span>
            <code className="shrink-0 font-mono text-muted-foreground text-xs">
              {shortId(v.id)}
            </code>
          </li>
        ))}
      </ul>
    </div>
  );
}
