// What a slot of the project page may read about the project and the
// version it is given, from the shared hooks (the query is shared with the
// page, so a slot adds no request). The slots take IDs only; a slot's owner
// may use these or its own hooks.
import { useProject } from '@/hooks/useProjects';
import { useVersions } from '@/hooks/useVersions';
import { isLinked } from '../model';

/** The project and whether it is linked to the connected server. */
export function useSlotProject(projectId: string) {
  const { data } = useProject(projectId);
  return { project: data, linked: isLinked(data) };
}

/** The version a slot is given, from the project's version list. */
export function useSlotVersion(projectId: string, versionId: string) {
  const { data } = useVersions(projectId);
  const versions = data?.versions ?? [];
  return {
    version: versions.find((v) => v.id === versionId),
    versions,
  };
}
