// The serving process: capabilities, version and the desktop window's
// dialogs. The pattern is described in useProjects.ts.

import { useMutation, useQuery } from '@tanstack/react-query';
import type { CapabilitiesResponse, SaveFileRequest } from '@/api/system';
import { systemApi } from '@/api/system';

export const systemKeys = {
  all: ['system'] as const,
  capabilities: () => [...systemKeys.all, 'capabilities'] as const,
  version: () => [...systemKeys.all, 'version'] as const,
};

/** GET /capabilities: read once, it does not change while the process runs. */
export function useCapabilities() {
  return useQuery({
    queryKey: systemKeys.capabilities(),
    queryFn: ({ signal }) => systemApi.capabilities(signal),
    staleTime: Number.POSITIVE_INFINITY,
  });
}

/** GET /version: read once. */
export function useVersionInfo() {
  return useQuery({
    queryKey: systemKeys.version(),
    queryFn: ({ signal }) => systemApi.version(signal),
    staleTime: Number.POSITIVE_INFINITY,
  });
}

/**
 * Whether the page runs in the desktop window. The API has no direct
 * signal for it; the desktop app alone has native dialogs, so a process
 * with the folder picker or the save dialog is the desktop app. This one
 * function decides it (and so how job logs are read: see useJobLog).
 */
export function isDesktopWindow(
  capabilities: CapabilitiesResponse | undefined,
): boolean {
  return !!(capabilities?.folder_picker || capabilities?.save_file);
}

/** POST /desktop/pick-folder: the chosen path, or null when cancelled. */
export function usePickFolder() {
  return useMutation({
    mutationFn: async () => (await systemApi.pickFolder())?.path ?? null,
  });
}

/** POST /desktop/save-file: the saved file, or null when cancelled. */
export function useSaveFile() {
  return useMutation({
    mutationFn: (body: SaveFileRequest) => systemApi.saveFile(body),
  });
}

/** POST /desktop/show-window. */
export function useShowWindow() {
  return useMutation({ mutationFn: () => systemApi.showWindow() });
}
