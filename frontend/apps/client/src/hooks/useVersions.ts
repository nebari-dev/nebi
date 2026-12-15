// Versions of a project. The pattern is described in useProjects.ts.
// Creating and deleting versions and changing tags are in the hooks.ts of
// src/pages/version-new and src/pages/project-detail.

import { useQuery } from '@tanstack/react-query';
import { versionsApi } from '@/api/versions';
import { pollEvery } from '@/lib/polling';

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
