// The projects list's own hooks: its search and sort in the shared list
// store, and install from a row, with the words of the prototype's toast.
// Uninstall and delete from a row use the project page's dialogs and
// hooks. Built on src/api and the shared key factories, as
// src/hooks/useProjects.ts describes; the row never calls the API.

import { type NamedVersion, versionName } from '@nebi/ui/lib/version-name';
import { useQueryClient } from '@tanstack/react-query';
import { useRef } from 'react';
import { projectsApi } from '@/api/projects';
import type { ProjectSummary } from '@/api/types';
import { versionsApi } from '@/api/versions';
import { projectKeys } from '@/hooks/useProjects';
import { useStartJob } from '@/hooks/useStartJob';
import { useListState } from '@/store/listState';
import {
  installedVersion,
  nextSort,
  type ProjectsSort,
  readSort,
  type SortColumn,
} from './listModel';
import { useProjectsListPageState } from './store';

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
 * latest. The toast names the version the install job installs
 * (version_id, which it carries from the start), or else the one the row
 * asked for (x03). While it runs, the row keeps the version it had.
 */
export function useInstallFromList(project: ProjectSummary) {
  const refresh = useRefreshList();
  const keep = useProjectsListPageState((s) => s.keep);
  const projectId = project.id ?? '';
  const latest = project.latest_version;
  // The version each install job installs, by job ID, once known.
  const named = useRef(new Map<string, NamedVersion>());
  const start = useStartJob(
    async (versionId: string | undefined) => {
      const had = installedVersion(project);
      const answer = await projectsApi.install(
        projectId,
        versionId ? { version_id: versionId } : {},
      );
      const job = answer?.job;
      if (job?.id) {
        const jobId = job.id;
        if (had) keep(projectId, { version: had, jobId });
        const id = job.version_id || versionId;
        if (id && latest?.id === id) {
          named.current.set(jobId, { id, description: latest.description });
        } else if (id) {
          // Best effort: without it the toast names the version by its ID.
          named.current.set(jobId, { id });
          versionsApi
            .get(projectId, id)
            .then((v) =>
              named.current.set(jobId, { id, description: v.description }),
            )
            .catch(() => undefined);
        }
      }
      void refresh();
      return answer;
    },
    {
      completed: (job) => {
        const version =
          named.current.get(job.id ?? '') ??
          (job.version_id ? { id: job.version_id } : undefined);
        return {
          title: 'Version installed',
          description: version ? `${versionName(version)}. ${READY}` : READY,
        };
      },
      onCompleted: () => keep(projectId, null),
      failed: 'Version couldn’t install',
    },
  );
  return start;
}
