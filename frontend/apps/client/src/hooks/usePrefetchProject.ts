// Reads what the project page opens with before it is opened: when the
// pointer rests on a link to a project or to one of its versions, or the
// link has the focus. The page then shows its data at once, or finds the
// read under way.
import { type QueryClient, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { projectsApi } from '@/api/projects';
import { versionsApi } from '@/api/versions';
import { projectKeys } from './useProjects';
import { versionKeys } from './useVersions';

/** How long the pointer rests on a link before it counts. */
const REST_MS = 60;
/** What was read this recently is not read again for a link. */
const FRESH_MS = 5_000;

interface Target {
  projectId: string;
  /** The version the page will show, by its full ID. */
  versionId?: string | null;
}

function prefetch(client: QueryClient, { projectId, versionId }: Target) {
  void client.prefetchQuery({
    queryKey: projectKeys.detail(projectId),
    queryFn: ({ signal }) => projectsApi.get(projectId, signal),
    staleTime: FRESH_MS,
  });
  void client.prefetchQuery({
    queryKey: versionKeys.list(projectId),
    queryFn: ({ signal }) => versionsApi.list(projectId, signal),
    staleTime: FRESH_MS,
  });
  if (versionId) prefetchSpec(client, projectId, versionId);
}

function prefetchSpec(
  client: QueryClient,
  projectId: string,
  versionId: string,
) {
  void client.prefetchQuery({
    queryKey: versionKeys.spec(projectId, versionId),
    queryFn: ({ signal }) => versionsApi.spec(projectId, versionId, signal),
    // A version's files never change (onceRead in useVersions).
    staleTime: Number.POSITIVE_INFINITY,
  });
}

/** Runs read once the pointer rests on an element, or it takes the focus. */
function useReadOnRest(read: () => void) {
  const timer = useRef<number | undefined>(undefined);
  const stop = () => window.clearTimeout(timer.current);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  return {
    onPointerEnter: () => {
      stop();
      timer.current = window.setTimeout(read, REST_MS);
    },
    onPointerLeave: stop,
    onFocus: read,
  };
}

/** The handlers of a link to a project. */
export function usePrefetchProject(target: Target) {
  const client = useQueryClient();
  return useReadOnRest(() => prefetch(client, target));
}

/** The handlers of a link to another version of the project on screen. */
export function usePrefetchVersion(projectId: string, versionId: string) {
  const client = useQueryClient();
  return useReadOnRest(() => prefetchSpec(client, projectId, versionId));
}

const FULL_ID = /^[0-9a-f]{64}$/;

/**
 * Reads a version's specification with its project, not after it, when the
 * full ID of the version is known before the project is read. Once per
 * project: the page itself reads the versions chosen later.
 */
export function usePrefetchSpec(projectId: string, versionId?: string | null) {
  const client = useQueryClient();
  // biome-ignore lint/correctness/useExhaustiveDependencies: once per project.
  useEffect(() => {
    if (versionId && FULL_ID.test(versionId)) {
      prefetchSpec(client, projectId, versionId);
    }
  }, [projectId]);
}
