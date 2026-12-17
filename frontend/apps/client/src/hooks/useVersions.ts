// Versions of a project. The pattern is described in useProjects.ts.
// Creating and deleting versions and changing tags are in the hooks.ts of
// src/pages/version-new and src/pages/project-detail.

import { useQuery } from '@tanstack/react-query';
import { type VersionPackages, versionsApi } from '@/api/versions';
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

/**
 * How long what is read from a version's files stays fresh: for good, once
 * it is read. A version's ID is the hash of its pixi.toml and pixi.lock,
 * so its specification, its packages and the files themselves never change
 * under that ID. They are not read again when a job ends and the project's
 * keys are invalidated: reading them again could only fail, with a 404,
 * for a version a rebase just moved to another ID or a reset to the server
 * just deleted, while the page still shows it for a moment. A read that
 * has no answer yet, or failed, is tried again as usual.
 */
export const onceRead = (query: { state: { data: unknown } }) =>
  query.state.data === undefined ? 0 : ('static' as const);

/** GET /projects/{id}/versions/{version}/packages. */
export function useVersionPackages(
  projectId: string,
  version: string,
  platform?: string,
  enabled = true,
  /**
   * Whether the answer for the last platform stays, as placeholder data,
   * while another platform of the same version is read.
   */
  keepPlatform = false,
) {
  return useQuery({
    queryKey: versionKeys.packages(projectId, version, platform),
    queryFn: ({ signal }) =>
      versionsApi.packages(projectId, version, platform, signal),
    staleTime: onceRead,
    enabled,
    placeholderData: (data: VersionPackages | undefined, previous) =>
      keepPlatform &&
      previous?.queryKey[1] === projectId &&
      previous.queryKey[3] === version
        ? data
        : undefined,
  });
}

/** GET /projects/{id}/versions/{version}/spec. */
export function useVersionSpec(projectId: string, version: string) {
  return useQuery({
    queryKey: versionKeys.spec(projectId, version),
    queryFn: ({ signal }) => versionsApi.spec(projectId, version, signal),
    staleTime: onceRead,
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
    staleTime: onceRead,
  });
}
