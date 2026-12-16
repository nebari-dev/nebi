// The project page's own hooks, built on the shared API modules and key
// factories: the writes of this page with the words of its toasts, the
// clipboard, and the archive download (assumption 42 of
// https://github.com/nebari-dev/nebi/issues/740).
import { toast } from '@nebi/ui/components/ui/toast';
import { type NamedVersion, versionName } from '@nebi/ui/lib/version-name';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useRef } from 'react';
import { jobsApi } from '@/api/jobs';
import { type ProjectList, projectsApi } from '@/api/projects';
import { systemApi } from '@/api/system';
import type { Job, ProjectDetail } from '@/api/types';
import { versionsApi } from '@/api/versions';
import { jobKeys, useJob } from '@/hooks/useJobs';
import { projectKeys } from '@/hooks/useProjects';
import { useStartJob } from '@/hooks/useStartJob';
import { syncKeys } from '@/hooks/useSync';
import { versionKeys } from '@/hooks/useVersions';
import { errorText } from '@/lib/errors';
import { isLocal, type PageVersion } from './model';
import { useProjectPageState } from './store';

/**
 * Refetches the project's data. The queries of a version named in `gone`
 * are left alone: that version was deleted, and they would answer 404.
 */
function useInvalidateProject(projectId: string) {
  const queryClient = useQueryClient();
  return (gone?: string) =>
    Promise.all([
      queryClient.invalidateQueries({
        queryKey: versionKeys.project(projectId),
        predicate: (q) => !gone || !q.queryKey.includes(gone),
      }),
      queryClient.invalidateQueries({ queryKey: projectKeys.all }),
      queryClient.invalidateQueries({ queryKey: syncKeys.project(projectId) }),
    ]);
}

/**
 * POST /projects/{id}/install of one version, watched, with the toast of
 * the prototype: "Version installed" / "“…” (…). Ready to use on this
 * machine."
 */
export function useInstallVersion(projectId: string, version?: PageVersion) {
  const setInstall = useProjectPageState((s) => s.setInstall);
  const queryClient = useQueryClient();
  const name = version ? versionName(version) : '';
  return useStartJob(
    async ({ versionId, force }: { versionId: string; force?: boolean }) => {
      const answer = await projectsApi.install(projectId, {
        version_id: versionId,
        force: force || undefined,
      });
      setInstall(projectId, { versionId, jobId: answer?.job?.id });
      // The project is installing now: show it without waiting for a poll.
      await queryClient.invalidateQueries({ queryKey: projectKeys.all });
      return answer;
    },
    {
      running: name ? `Installing ${name}…` : undefined,
      completed: () => ({
        title: 'Version installed',
        description: name
          ? `${name}. Ready to use on this machine.`
          : 'Ready to use on this machine.',
      }),
      failed: 'Version couldn’t install',
    },
  );
}

/** POST /projects/{id}/uninstall, watched: "Version uninstalled". */
export function useUninstallVersion(
  projectId: string,
  version?: NamedVersion,
  freed?: string | null,
) {
  const name = version ? versionName(version) : '';
  const freedText = freed ? `Freed ${freed} on this machine.` : '';
  const queryClient = useQueryClient();
  return useStartJob(
    async () => {
      const answer = await projectsApi.uninstall(projectId);
      await queryClient.invalidateQueries({ queryKey: projectKeys.all });
      return answer;
    },
    {
      running: name ? `Uninstalling ${name}…` : undefined,
      completed: () => ({
        title: 'Version uninstalled',
        description:
          [name, freedText].filter(Boolean).join('. ') ||
          'Nothing is installed.',
      }),
    },
  );
}

/**
 * DELETE /projects/{id}/versions/{version}, with or without its
 * publications. `onDeleted` runs first, even if the caller has unmounted:
 * it leaves the page, whose details read the version that is now gone.
 * Then the version leaves the cached list, so the page left for doesn't
 * select it, and the rest is refetched, without the version's own queries.
 */
export function useDeleteVersion(
  projectId: string,
  onDeleted?: (versionId: string) => void,
) {
  const queryClient = useQueryClient();
  const invalidate = useInvalidateProject(projectId);
  const deleted = useRef(onDeleted);
  deleted.current = onDeleted;
  return useMutation({
    mutationFn: ({
      versionId,
      forgetPublications,
    }: {
      versionId: string;
      forgetPublications?: boolean;
    }) => versionsApi.remove(projectId, versionId, forgetPublications),
    onSuccess: (_, { versionId }) => {
      deleted.current?.(versionId);
      queryClient.setQueryData<Awaited<ReturnType<typeof versionsApi.list>>>(
        versionKeys.list(projectId),
        (old) =>
          old && {
            ...old,
            versions: old.versions?.filter((v) => v.id !== versionId),
          },
      );
      void invalidate(versionId);
    },
  });
}

/** PUT and DELETE /projects/{id}/tags/{tag}: one write each, no job. */
export function useTagWrites(projectId: string) {
  const invalidate = useInvalidateProject(projectId);
  const put = useMutation({
    mutationFn: ({
      tag,
      versionId,
      move,
    }: {
      tag: string;
      versionId: string;
      move?: boolean;
    }) =>
      versionsApi.setTag(projectId, tag, {
        version_id: versionId,
        move: move || undefined,
      }),
    onSuccess: () => invalidate(),
  });
  const remove = useMutation({
    mutationFn: ({ tag, versionId }: { tag: string; versionId: string }) =>
      versionsApi.deleteTag(projectId, tag, versionId),
    onSuccess: () => invalidate(),
  });
  return { put, remove };
}

/**
 * DELETE /projects/{id}, from the project page or the projects list: the
 * records only (204), or with the folder too, in a delete_files job that
 * is watched. The project leaves the cached list at once; the rest is
 * marked stale, not refetched: the project page still shows the project,
 * which is gone, until it leaves for the list.
 */
export function useDeleteProject(projectId: string, name: string) {
  const queryClient = useQueryClient();
  return useStartJob(
    async (deleteFiles: boolean) => {
      const answer = await projectsApi.remove(projectId, deleteFiles);
      if (!answer) {
        toast.add({
          type: 'success',
          title: `${name} deleted`,
          description: 'Its folder stays on this machine.',
        });
      }
      queryClient.setQueryData<ProjectList>(
        projectKeys.list(),
        (old) =>
          old && {
            ...old,
            projects: old.projects?.filter((p) => p.id !== projectId),
          },
      );
      await queryClient.invalidateQueries({
        queryKey: projectKeys.all,
        refetchType: 'none',
      });
      return answer;
    },
    {
      running: `Deleting ${name}…`,
      completed: () => ({
        title: `${name} deleted`,
        description: 'Its folder was removed from this machine.',
      }),
      failed: `Couldn’t delete the folder of ${name}`,
    },
  );
}

/** Copies text and says so in a toast, as the prototype's "Path copied". */
export async function copyWithToast(
  text: string,
  copied: { title: string; description?: string },
  failed: string,
): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toast.add({ type: 'success', ...copied });
  } catch {
    toast.add({
      type: 'error',
      title: failed,
      description: 'Your browser blocked clipboard access.',
    });
  }
}

/**
 * Saves a version's archive with the desktop app's native dialog
 * (POST /desktop/save-file); null when the user cancelled. In a browser
 * the download is a plain link instead.
 */
export function useSaveArchive(projectId: string) {
  return useMutation({
    mutationFn: (versionId: string) =>
      systemApi.saveFile({
        kind: 'version_archive',
        project_id: projectId,
        version: versionId,
      }),
    onSuccess: (saved) => {
      if (!saved) return;
      toast.add({
        type: 'success',
        title: 'Archive saved',
        description: saved.path,
      });
    },
    onError: (error) => {
      toast.add({
        type: 'error',
        title: 'Couldn’t save the archive',
        description: errorText(error),
      });
    },
  });
}

/**
 * The last failed install of a project (state install_failed), and the
 * version it was for: the job's version_id, which an install job carries
 * from its start, also when it fails. The job is the project's job_id, or
 * else its last install job (GET /jobs?type=install&limit=1). When neither
 * names a version: the version an install of this page was for, or else
 * the project's only version that is not installed, or none.
 */
export function useFailedInstall(
  project: ProjectDetail,
  versions: PageVersion[],
): { versionId?: string; job?: Job } {
  const projectId = project.id ?? '';
  const failed = project.state === 'install_failed';
  const own = useJob(failed ? (project.job_id ?? undefined) : undefined);
  const query = { project_id: projectId, type: 'install', limit: 1 };
  const last = useQuery({
    queryKey: jobKeys.list(query),
    queryFn: ({ signal }) => jobsApi.list(query, signal),
    enabled: failed && !project.job_id,
  });
  const pageInstall = useProjectPageState((s) => s.installs[projectId]);
  if (!failed) return {};
  const job = own.data ?? last.data?.jobs?.[0];
  const notInstalled = versions.filter((v) => isLocal(v) && !v.installed);
  const versionId =
    job?.version_id ||
    pageInstall?.versionId ||
    (notInstalled.length === 1 ? notInstalled[0].id : undefined);
  return { versionId, job };
}

/**
 * The install running on a project (state installing), wherever it was
 * started: this page, the projects list, the CLI or another window. The
 * version is the one an install of this page was for, or else the job's
 * version_id, which an install job carries from its start, or else the
 * newest (a new version installing after it is recorded, or a new
 * project's first install). Undefined while the job of an install the page
 * did not start is still being read, so no version is marked by mistake.
 */
export function useActiveInstall(
  project: ProjectDetail,
): { jobId: string; versionId: string | undefined } | undefined {
  const projectId = project.id ?? '';
  const jobId =
    project.state === 'installing' ? (project.job_id ?? undefined) : undefined;
  const pageInstall = useProjectPageState((s) => s.installs[projectId]);
  const own = pageInstall?.jobId === jobId ? pageInstall : undefined;
  const job = useJob(jobId);
  if (!jobId) return undefined;
  if (own) {
    return {
      jobId,
      versionId: own.versionId || (project.latest_version_id ?? undefined),
    };
  }
  if (!job.data) return undefined;
  return {
    jobId,
    versionId: job.data.version_id || (project.latest_version_id ?? undefined),
  };
}
