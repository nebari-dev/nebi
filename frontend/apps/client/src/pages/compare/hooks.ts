// The compare screen's reads beyond the shared hooks: the resolved packages
// of one side, only once the comparison says which platform and that the
// side's lock can be read (a lock that cannot be read is the comparison's
// to report, not a failed request of its own). Built on the shared API
// module and query keys, so it shares its cache with the project page.
import { useQuery } from '@tanstack/react-query';
import { versionsApi } from '@/api/versions';
import { onceRead, versionKeys } from '@/hooks/useVersions';

/** GET /projects/{id}/versions/{version}/packages, when enabled. */
export function useSidePackages(
  projectId: string,
  version: string | undefined,
  platform: string | undefined,
  enabled: boolean,
) {
  return useQuery({
    queryKey: versionKeys.packages(projectId, version ?? '', platform),
    queryFn: ({ signal }) =>
      versionsApi.packages(projectId, version ?? '', platform, signal),
    enabled: enabled && !!version,
    staleTime: onceRead,
  });
}
