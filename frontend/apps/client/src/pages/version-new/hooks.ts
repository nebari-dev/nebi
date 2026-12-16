// POST /projects/{id}/versions from the new-version page, with the words
// of its toasts. An unchanged copy answers 201 with the version; a change
// answers 202 with the solve job (and the version, with install, when it
// was recorded at once).
import { type NamedVersion, versionName } from '@nebi/ui/lib/version-name';
import { type QueryClient, useQueryClient } from '@tanstack/react-query';
import type { ServerStatusResponse } from '@/api/server';
import type { ProjectSync } from '@/api/sync';
import type { ProjectDetail } from '@/api/types';
import type { CreateVersionRequest } from '@/api/versions';
import { versionsApi } from '@/api/versions';
import { linkProblem } from '@/features/sync/words';
import { projectKeys } from '@/hooks/useProjects';
import { serverKeys } from '@/hooks/useServer';
import { useStartJob } from '@/hooks/useStartJob';
import { syncKeys } from '@/hooks/useSync';
import { versionKeys } from '@/hooks/useVersions';
import type { JobMessages, JobToastAction } from '@/store/watchedJobs';
import { isLinked } from '../project-detail/model';
import { useProjectPageState } from '../project-detail/store';

/**
 * Whether a version of the project can be pushed now, as the toolbar's
 * Push to server would allow it: the project is linked to the connected
 * server, the server is reachable and signed in, and the server project is
 * neither gone nor no longer shared.
 */
export function canPushNow(
  project: Pick<ProjectDetail, 'server_links' | 'sync_state'> | undefined,
  server: ServerStatusResponse | undefined,
  sync?: Pick<ProjectSync, 'state'>,
): boolean {
  const connection = server?.connection;
  return (
    isLinked(project) &&
    !!connection &&
    !connection.auth_expired &&
    !connection.unreachable_since &&
    !linkProblem(sync?.state ?? project?.sync_state)
  );
}

/** Whether the project can push now, from what the window has read. */
function canPushFromCache(queryClient: QueryClient, projectId: string) {
  return canPushNow(
    queryClient.getQueryData<ProjectDetail>(projectKeys.detail(projectId)),
    queryClient.getQueryData<ServerStatusResponse>(serverKeys.status()),
    queryClient.getQueryData<ProjectSync>(syncKeys.project(projectId)),
  );
}

/**
 * The "Push to server" of the toast of a created version (screens/c17):
 * it opens the version and leaves the push to the project page, which
 * runs it as its toolbar's Push to server does.
 */
export function pushToServerAction(
  projectId: string,
  versionId: string,
): JobToastAction {
  return {
    label: 'Push to server',
    onClick: ({ navigate }) => {
      useProjectPageState.getState().setPushRequest({ projectId, versionId });
      navigate(`/projects/${projectId}/versions/${versionId}`);
    },
  };
}

/**
 * The words of the create_version job's toasts. A version is named only
 * once it exists, by the ID the job reports when it records it
 * (version_id), as assumption 31 of
 * https://github.com/nebari-dev/nebi/issues/740 names every version. While
 * the job runs there is no ID yet, so the running toast keeps the default
 * words, "Creating a version of <project>…". Without install the toast
 * says what the prototype's "Version created" toast says: the new version,
 * from the one it started from.
 */
export function createVersionMessages(
  description: string,
  source: NamedVersion,
  page: {
    projectId: string;
    /** Whether the version can be pushed now, read when the job ends. */
    canPush: () => boolean;
  } = { projectId: '', canPush: () => false },
): JobMessages {
  return {
    // The project page the form left for selects the new version, as the
    // prototype's does; a page the user moved to since stays.
    onCompleted: (job, { pathname, navigate }) => {
      if (
        page.projectId &&
        job.version_id &&
        pathname === `/projects/${page.projectId}`
      ) {
        navigate(`/projects/${page.projectId}/versions/${job.version_id}`);
      }
    },
    completed: (job) => {
      const name = job.version_id
        ? versionName({ id: job.version_id, description })
        : null;
      // With install, the create_version job's last stage is the install.
      return job.stage === 'install'
        ? {
            title: 'Version created and installed',
            description: name
              ? `${name}. Ready to use on this machine.`
              : 'Ready to use on this machine.',
          }
        : {
            title: 'Version created',
            description: name
              ? `${name}, from ${versionName(source)}`
              : undefined,
            // Push to server when it can go now, else no action (c17).
            action:
              job.version_id && page.projectId && page.canPush()
                ? pushToServerAction(page.projectId, job.version_id)
                : null,
          };
    },
    failed: 'Version couldn’t be created',
  };
}

export function useCreateVersionFromPage(
  projectId: string,
  description: string,
  source: NamedVersion,
) {
  const queryClient = useQueryClient();
  return useStartJob(
    async (body: CreateVersionRequest) => {
      const created = await versionsApi.create(projectId, body);
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: versionKeys.project(projectId),
        }),
        queryClient.invalidateQueries({ queryKey: projectKeys.all }),
      ]);
      return created;
    },
    createVersionMessages(description, source, {
      projectId,
      canPush: () => canPushFromCache(queryClient, projectId),
    }),
  );
}

/** Whether the project can push now, for the toast of a 201 (an unchanged copy). */
export function useCanPushNow(projectId: string) {
  const queryClient = useQueryClient();
  return () => canPushFromCache(queryClient, projectId);
}
