import { cn } from '@nebi/ui/lib/utils';
import {
  type NamedVersion,
  versionIdName,
  versionName,
} from '@nebi/ui/lib/version-name';

interface VersionNameProps {
  version: NamedVersion;
  /**
   * When space runs out, shorten the description inside the quotes and
   * keep the ID: “Added the pytorch…” (3e7f0c8). Without it the name wraps.
   */
  truncate?: boolean;
  className?: string;
}

/**
 * A version named in running text, in semibold: “Added seaborn” (4a2e9f1).
 * The same characters as versionName() returns. Not for a version's own
 * row or the details header, where the description and the ID stay apart.
 */
export function VersionName({
  version,
  truncate,
  className,
}: VersionNameProps) {
  const description = (version.description ?? '').trim();
  if (!truncate || !description) {
    return (
      <span data-slot="version-name" className={cn('font-semibold', className)}>
        {versionName(version)}
      </span>
    );
  }
  return (
    <span
      data-slot="version-name"
      title={versionName(version)}
      className={cn(
        'inline-flex min-w-0 max-w-full items-baseline font-semibold',
        className,
      )}
    >
      <span className="truncate">{`“${description}`}</span>
      <span className="shrink-0 whitespace-nowrap">{`” ${versionIdName(version.id)}`}</span>
    </span>
  );
}
