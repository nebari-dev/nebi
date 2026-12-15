// The projects list's own hooks: its search and sort in the shared list
// store, and install, uninstall and delete from a row, each with the words
// of the prototype's toasts. Built on src/api and the shared key factories,
// as src/hooks/useProjects.ts describes; the row never calls the API.

import { formatBytes } from '@nebi/ui/lib/format-bytes';
import { versionName } from '@nebi/ui/lib/version-name';
import { useQueryClient } from '@tanstack/react-query';
import { projectsApi } from '@/api/projects';
import type { ProjectSummary } from '@/api/types';
import { projectKeys } from '@/hooks/useProjects';
import { useStartJob } from '@/hooks/useStartJob';
import { useListState } from '@/store/listState';
import {
  nextSort,
  type ProjectsSort,
  readSort,
  type SortColumn,
} from './listModel';

/** The list's search and sort, kept while the window is open (745, 14). */
export function useProjectsListState() {
  const search = useListState((s) => s.projects.search);
  const stored = useListState((s) => s.projects.sort);
  const setProjects = useListState((s) => s.setProjects);
  const sort: ProjectsSort = readSort(stored);
  return {
    search,
    sort,
    setSearch: (value: string) => setProjects({ search: value }),
    sortBy: (column: SortColumn) =>
      setProjects({ sort: nextSort(sort, column) }),
  };
}

/**
 * Refreshes the list as soon as a job is accepted, so the row shows the
 * job's state at once rather than at the next poll.
 */
function useRefreshList() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: projectKeys.list() });
}

const READY = 'Ready to use on this machine.';

/**
 * POST /projects/{id}/install from a row. With versionId (Install latest)
 * that version; without it (Install) the API's default: the version
 * installed last, else the one whose install did not finish, else the
 * latest.
 */
export function useInstallFromList(project: ProjectSummary) {
  const refresh = useRefreshList();
  const latest = project.latest_version;
  const start = useStartJob(
    async (versionId: string | undefined) => {
      const answer = await projectsApi.install(
        project.id ?? '',
        versionId ? { version_id: versionId } : {},
      );
      void refresh();
      return answer;
    },
    {
      completed: (job) => ({
        title: 'Version installed',
        description:
          latest?.id && job.version_id === latest.id
            ? `${versionName({ id: latest.id, description: latest.description })}. ${READY}`
            : READY,
      }),
      failed: 'Version couldn’t install',
    },
  );
  return start;
}

/** POST /projects/{id}/uninstall from a row's Uninstall dialog. */
export function useUninstallFromList(project: ProjectSummary) {
  const refresh = useRefreshList();
  const installed = project.installed_version;
  const size = formatBytes(project.size_bytes);
  return useStartJob(
    async () => {
      const answer = await projectsApi.uninstall(project.id ?? '');
      void refresh();
      return answer;
    },
    {
      completed: () => ({
        title: 'Version uninstalled',
        description: [
          installed?.id
            ? `${versionName({ id: installed.id, description: installed.description })}.`
            : null,
          size ? `Freed ${size} on this machine.` : null,
        ]
          .filter(Boolean)
          .join(' '),
      }),
    },
  );
}

/**
 * DELETE /projects/{id} from a row's menu. Without deleteFiles the records
 * go at once (204); with it the folder is removed by a delete_files job,
 * watched like any other.
 */
export function useDeleteFromList(project: ProjectSummary) {
  const queryClient = useQueryClient();
  const name = project.name ?? '';
  return useStartJob(
    async (deleteFiles: boolean) => {
      const answer = await projectsApi.remove(project.id ?? '', deleteFiles);
      await queryClient.invalidateQueries({ queryKey: projectKeys.all });
      return answer;
    },
    {
      running: `Deleting ${name}…`,
      completed: () => ({
        title: 'Project deleted',
        description: `${name} and its folder are gone from this machine.`,
      }),
      failed: `Couldn’t delete the folder of ${name}`,
    },
  );
}
