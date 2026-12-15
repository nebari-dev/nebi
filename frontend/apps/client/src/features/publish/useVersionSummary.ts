// The version a publish piece is about, read from the project's version
// list (the query the version rail reads too, so a piece adds no request),
// and the day it was made in the prototype's short form.
import { useVersions } from '@/hooks/useVersions';

/** The version with this ID, or the one whose ID starts with it. */
export function useVersionSummary(projectId: string, versionId: string) {
  const versions = useVersions(projectId);
  const version = versions.data?.versions?.find(
    (v) => v.id === versionId || (!!versionId && !!v.id?.startsWith(versionId)),
  );
  return { ...versions, version };
}

/** "2 Dec", with the year when it is not this year: "2 Dec 2025". */
export function shortDay(iso: string | undefined, now = new Date()): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleDateString('en-GB', {
    day: 'numeric',
    month: 'short',
    ...(date.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }),
  });
}
