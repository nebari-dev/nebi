// POST /projects/{id}/versions from the new-version page, with the words
// of its toasts. An unchanged copy answers 201 with the version; a change
// answers 202 with the solve job (and the version, with install, when it
// was recorded at once).
import { useQueryClient } from '@tanstack/react-query';
import type { CreateVersionRequest } from '@/api/versions';
import { versionsApi } from '@/api/versions';
import { projectKeys } from '@/hooks/useProjects';
import { useStartJob } from '@/hooks/useStartJob';
import { versionKeys } from '@/hooks/useVersions';

export function useCreateVersionFromPage(
  projectId: string,
  description: string,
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
    {
      running: `Creating “${description}”…`,
      // With install, the create_version job's last stage is the install.
      completed: (job) =>
        job.stage === 'install'
          ? {
              title: 'Version created and installed',
              description: `“${description}”. Ready to use on this machine.`,
            }
          : {
              title: 'Version created',
              description: `“${description}” is the newest version.`,
            },
      failed: 'Version couldn’t be created',
    },
  );
}
