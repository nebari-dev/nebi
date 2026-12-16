// Importing a project from a registry, watching its job with the words of
// the prototype's import toasts ("Importing ml-baseline…", "ml-baseline
// imported and installed"), which depend on the name and on whether it
// installs, so they are given per call.
import { useMutation } from '@tanstack/react-query';
import { type ImportFromRegistryRequest, projectsApi } from '@/api/projects';
import { importCancelled } from '@/lib/jobs';
import { useWatchedJobs } from '@/store/watchedJobs';

/** POST /projects/import-from-registry, watching the registry_import job. */
export function useImportProject() {
  const watch = useWatchedJobs((s) => s.watch);
  return useMutation({
    mutationFn: (body: ImportFromRegistryRequest) =>
      projectsApi.importFromRegistry(body),
    onSuccess: (answer, body) => {
      const job = answer?.job;
      if (!job?.id) return;
      const name = body.name ?? '';
      watch(job, {
        running: `Importing ${name}…`,
        completed: () => ({
          title: body.install
            ? `${name} imported and installed`
            : `${name} imported`,
        }),
        failed: `Couldn’t import ${name}`,
        cancelled: importCancelled(name, !!body.install),
      });
    },
  });
}
