// The serving process: its version and capabilities, and the desktop
// window's native dialogs (folder picker, save file, show window).
import { request, requestOrNoContent } from './http';
import type { BodyOf, ResponseOf } from './types';

export type CapabilitiesResponse = ResponseOf<'/capabilities', 'get', 200>;
export type VersionInfo = ResponseOf<'/version', 'get', 200>;
export type PickedFolder = ResponseOf<'/desktop/pick-folder', 'post', 200>;
export type SaveFileRequest = BodyOf<'/desktop/save-file', 'post'>;
export type SavedFile = ResponseOf<'/desktop/save-file', 'post', 200>;

export const systemApi = {
  /** GET /capabilities: what the serving process can do. */
  capabilities: (signal?: AbortSignal) =>
    request<CapabilitiesResponse>('/capabilities', { signal }),

  /** GET /version: the build of the serving process. */
  version: (signal?: AbortSignal) =>
    request<VersionInfo>('/version', { signal }),

  /** POST /desktop/pick-folder: the chosen folder, or null when cancelled. */
  pickFolder: () =>
    requestOrNoContent<PickedFolder>('/desktop/pick-folder', {
      method: 'POST',
    }),

  /** POST /desktop/save-file: saves an archive or a log; null when cancelled. */
  saveFile: (body: SaveFileRequest) =>
    requestOrNoContent<SavedFile>('/desktop/save-file', {
      method: 'POST',
      body,
    }),

  /** POST /desktop/show-window: brings the desktop window to the front. */
  showWindow: () => request<void>('/desktop/show-window', { method: 'POST' }),
};
