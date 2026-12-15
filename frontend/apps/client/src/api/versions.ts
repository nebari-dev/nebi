// Versions of a project and their tags: list, create, read, delete, the
// files of a version, and the tags. One typed function per operation.
import { apiPath, apiUrl, request, requestText } from './http';
import type { BodyOf, ResponseOf } from './types';

export type VersionList = ResponseOf<'/projects/{id}/versions', 'get', 200>;
export type CreateVersionRequest = BodyOf<'/projects/{id}/versions', 'post'>;
export type CreatedVersion = ResponseOf<'/projects/{id}/versions', 'post', 201>;
export type VersionPackages = ResponseOf<
  '/projects/{id}/versions/{version}/packages',
  'get',
  200
>;
export type VersionSpec = ResponseOf<
  '/projects/{id}/versions/{version}/spec',
  'get',
  200
>;
export type ProjectTag = ResponseOf<'/projects/{id}/tags/{tag}', 'get', 200>;
export type SetTagRequest = BodyOf<'/projects/{id}/tags/{tag}', 'put'>;
export type VersionResource = ResponseOf<
  '/projects/{id}/versions/{version}',
  'get',
  200
>;

const versionPath = (id: string, version: string) =>
  apiPath('/projects/{id}/versions/{version}', { id, version });

export const versionsApi = {
  /** GET /projects/{id}/versions: the project's versions, newest first. */
  list: (id: string, signal?: AbortSignal) =>
    request<VersionList>(apiPath('/projects/{id}/versions', { id }), {
      signal,
    }),

  /**
   * POST /projects/{id}/versions: creates a version. It answers 201 when
   * the version is made at once, 202 with the job that locks it otherwise;
   * both carry the same body.
   */
  create: (id: string, body: CreateVersionRequest) =>
    request<CreatedVersion>(apiPath('/projects/{id}/versions', { id }), {
      method: 'POST',
      body,
    }),

  /** GET /projects/{id}/versions/{version}: one version, by ID or tag. */
  get: (id: string, version: string, signal?: AbortSignal) =>
    request<VersionResource>(versionPath(id, version), { signal }),

  /**
   * DELETE /projects/{id}/versions/{version}: deletes a version; with
   * forgetPublications it also forgets the version's publications.
   */
  remove: (id: string, version: string, forgetPublications = false) =>
    request<void>(versionPath(id, version), {
      method: 'DELETE',
      query: forgetPublications ? { forget_publications: true } : undefined,
    }),

  /**
   * GET /projects/{id}/versions/{version}/archive: the URL of the
   * version's archive, for a download link (the browser fetches it with
   * the session cookie). The desktop window saves it with
   * systemApi.saveFile instead.
   */
  archiveUrl: (id: string, version: string) =>
    apiUrl(
      apiPath('/projects/{id}/versions/{version}/archive', { id, version }),
    ),

  /** GET /projects/{id}/versions/{version}/packages: resolved packages. */
  packages: (
    id: string,
    version: string,
    platform?: string,
    signal?: AbortSignal,
  ) =>
    request<VersionPackages>(
      apiPath('/projects/{id}/versions/{version}/packages', { id, version }),
      { query: { platform }, signal },
    ),

  /** GET /projects/{id}/versions/{version}/pixi.lock: the lock file's text. */
  pixiLock: (id: string, version: string, signal?: AbortSignal) =>
    requestText(
      apiPath('/projects/{id}/versions/{version}/pixi.lock', { id, version }),
      { signal },
    ),

  /** GET /projects/{id}/versions/{version}/pixi.toml: the manifest's text. */
  pixiToml: (id: string, version: string, signal?: AbortSignal) =>
    requestText(
      apiPath('/projects/{id}/versions/{version}/pixi.toml', { id, version }),
      { signal },
    ),

  /** GET /projects/{id}/versions/{version}/spec: the environment's specification. */
  spec: (id: string, version: string, signal?: AbortSignal) =>
    request<VersionSpec>(
      apiPath('/projects/{id}/versions/{version}/spec', { id, version }),
      { signal },
    ),

  /** GET /projects/{id}/tags/{tag}: the version a tag is on. */
  getTag: (id: string, tag: string, signal?: AbortSignal) =>
    request<ProjectTag>(apiPath('/projects/{id}/tags/{tag}', { id, tag }), {
      signal,
    }),

  /** PUT /projects/{id}/tags/{tag}: puts a tag on a version. */
  setTag: (id: string, tag: string, body: SetTagRequest) =>
    request<ProjectTag>(apiPath('/projects/{id}/tags/{tag}', { id, tag }), {
      method: 'PUT',
      body,
    }),

  /**
   * DELETE /projects/{id}/tags/{tag}: deletes a tag; versionId refuses the
   * delete when the tag has moved off that version since it was read.
   */
  deleteTag: (id: string, tag: string, versionId?: string) =>
    request<void>(apiPath('/projects/{id}/tags/{tag}', { id, tag }), {
      method: 'DELETE',
      query: { version_id: versionId },
    }),
};
