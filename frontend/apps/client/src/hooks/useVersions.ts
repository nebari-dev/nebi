// Versions and tags of a project. The pattern is described in useProjects.ts.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { CreateVersionRequest, SetTagRequest } from '@/api/versions';
import { versionsApi } from '@/api/versions';
import { pollEvery } from '@/lib/polling';
import { projectKeys } from './useProjects';
import { useStartJob } from './useStartJob';

export const versionKeys = {
  all: ['versions'] as const,
  project: (projectId: string) => [...versionKeys.all, projectId] as const,
  list: (projectId: string) =>
    [...versionKeys.project(projectId), 'list'] as const,
  detail: (projectId: string, version: string) =>
    [...versionKeys.project(projectId), 'detail', version] as const,
  packages: (projectId: string, version: string, platform?: string) =>
    [
      ...versionKeys.project(projectId),
      'packages',
      version,
      platform ?? null,
    ] as const,
  spec: (projectId: string, version: string) =>
    [...versionKeys.project(projectId), 'spec', version] as const,
  file: (projectId: string, version: string, name: 'pixi.toml' | 'pixi.lock') =>
    [...versionKeys.project(projectId), 'file', version, name] as const,
  tag: (projectId: string, tag: string) =>
    [...versionKeys.project(projectId), 'tag', tag] as const,
};

/** GET /projects/{id}/versions. */
export function useVersions(projectId: string) {
  return useQuery({
    queryKey: versionKeys.list(projectId),
    queryFn: ({ signal }) => versionsApi.list(projectId, signal),
    refetchInterval: pollEvery('idle'),
  });
}

/** GET /projects/{id}/versions/{version}. */
export function useVersion(projectId: string, version: string) {
  return useQuery({
    queryKey: versionKeys.detail(projectId, version),
    queryFn: ({ signal }) => versionsApi.get(projectId, version, signal),
  });
}

/** GET /projects/{id}/versions/{version}/packages. */
export function useVersionPackages(
  projectId: string,
  version: string,
  platform?: string,
) {
  return useQuery({
    queryKey: versionKeys.packages(projectId, version, platform),
    queryFn: ({ signal }) =>
      versionsApi.packages(projectId, version, platform, signal),
  });
}

/** GET /projects/{id}/versions/{version}/spec. */
export function useVersionSpec(projectId: string, version: string) {
  return useQuery({
    queryKey: versionKeys.spec(projectId, version),
    queryFn: ({ signal }) => versionsApi.spec(projectId, version, signal),
  });
}

/** GET .../pixi.toml or .../pixi.lock of a version, as text. */
export function useVersionFile(
  projectId: string,
  version: string,
  name: 'pixi.toml' | 'pixi.lock',
  enabled = true,
) {
  return useQuery({
    queryKey: versionKeys.file(projectId, version, name),
    queryFn: ({ signal }) =>
      name === 'pixi.toml'
        ? versionsApi.pixiToml(projectId, version, signal)
        : versionsApi.pixiLock(projectId, version, signal),
    enabled,
  });
}

/** GET /projects/{id}/tags/{tag}. */
export function useTag(projectId: string, tag: string) {
  return useQuery({
    queryKey: versionKeys.tag(projectId, tag),
    queryFn: ({ signal }) => versionsApi.getTag(projectId, tag, signal),
  });
}

function useInvalidateProject(projectId: string) {
  const queryClient = useQueryClient();
  return () =>
    Promise.all([
      queryClient.invalidateQueries({
        queryKey: versionKeys.project(projectId),
      }),
      queryClient.invalidateQueries({ queryKey: projectKeys.all }),
    ]);
}

/**
 * POST /projects/{id}/versions. A version made at once (201) has no job;
 * one that needs a lock (202) is watched like any job.
 */
export function useCreateVersion(projectId: string) {
  const invalidate = useInvalidateProject(projectId);
  return useStartJob(async (body: CreateVersionRequest) => {
    const created = await versionsApi.create(projectId, body);
    if (!created.job) await invalidate();
    return created;
  });
}

/** DELETE /projects/{id}/versions/{version}. */
export function useDeleteVersion(projectId: string) {
  const invalidate = useInvalidateProject(projectId);
  return useMutation({
    mutationFn: ({
      version,
      forgetPublications,
    }: {
      version: string;
      forgetPublications?: boolean;
    }) => versionsApi.remove(projectId, version, forgetPublications),
    onSuccess: invalidate,
  });
}

/** PUT /projects/{id}/tags/{tag}. */
export function useSetTag(projectId: string) {
  const invalidate = useInvalidateProject(projectId);
  return useMutation({
    mutationFn: ({ tag, ...body }: SetTagRequest & { tag: string }) =>
      versionsApi.setTag(projectId, tag, body),
    onSuccess: invalidate,
  });
}

/** DELETE /projects/{id}/tags/{tag}. */
export function useDeleteTag(projectId: string) {
  const invalidate = useInvalidateProject(projectId);
  return useMutation({
    mutationFn: ({ tag, versionId }: { tag: string; versionId?: string }) =>
      versionsApi.deleteTag(projectId, tag, versionId),
    onSuccess: invalidate,
  });
}
