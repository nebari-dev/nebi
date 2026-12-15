// POST /projects/{id}/versions from the new-version page, with the words
// of its toasts. An unchanged copy answers 201 with the version; a change
// answers 202 with the solve job (and the version, with install, when it
// was recorded at once).
import { type NamedVersion, versionName } from '@nebi/ui/lib/version-name';
import { useQueryClient } from '@tanstack/react-query';
import type { CreateVersionRequest } from '@/api/versions';
import { versionsApi } from '@/api/versions';
import { projectKeys } from '@/hooks/useProjects';
import { useStartJob } from '@/hooks/useStartJob';
import { versionKeys } from '@/hooks/useVersions';
import type { JobMessages } from '@/store/watchedJobs';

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
): JobMessages {
  return {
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
    createVersionMessages(description, source),
  );
}
