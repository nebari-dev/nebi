// Projects: GET/POST /projects, a project, its name and path checks, its
// install and uninstall, its server links and its working copy. One typed
// function per operation of the client API's spec; no component calls
// fetch.
import { apiPath, request } from './http';
import type { BodyOf, QueryOf, ResponseOf } from './types';

export type ProjectList = ResponseOf<'/projects', 'get', 200>;
export type CreateProjectRequest = BodyOf<'/projects', 'post'>;
export type CreatedProject = ResponseOf<'/projects', 'post', 202>;
export type ImportFromRegistryRequest = BodyOf<
  '/projects/import-from-registry',
  'post'
>;
export type ImportFromServerRequest = BodyOf<
  '/projects/import-from-server',
  'post'
>;
export type ProjectPath = ResponseOf<'/projects/default-path', 'get', 200>;
export type ValidatedName = ResponseOf<'/projects/validate-name', 'get', 200>;
export type ValidateNameQuery = QueryOf<'/projects/validate-name', 'get'>;
export type RenameProjectRequest = BodyOf<'/projects/{id}', 'patch'>;
export type RenamedProject = ResponseOf<'/projects/{id}', 'patch', 200>;
export type InstallRequest = BodyOf<'/projects/{id}/install', 'post'>;
export type JobResponse = ResponseOf<'/projects/{id}/install', 'post', 202>;
export type ServerLinkList = ResponseOf<
  '/projects/{id}/server-links',
  'get',
  200
>;
export type WorkingCopy = ResponseOf<'/projects/{id}/working-copy', 'get', 200>;
export type RecordWorkingCopyRequest = BodyOf<
  '/projects/{id}/working-copy/record',
  'post'
>;
export type RecordedVersion = ResponseOf<
  '/projects/{id}/working-copy/record',
  'post',
  201
>;
export type ProjectDetailResponse = ResponseOf<'/projects/{id}', 'get', 200>;

export const projectsApi = {
  /** GET /projects: every local project, ordered by name. */
  list: (signal?: AbortSignal) => request<ProjectList>('/projects', { signal }),

  /** POST /projects: creates a project; the answer carries its create job. */
  create: (body: CreateProjectRequest) =>
    request<CreatedProject>('/projects', { method: 'POST', body }),

  /** POST /projects/import-from-registry: imports a project from a registry. */
  importFromRegistry: (body: ImportFromRegistryRequest) =>
    request<CreatedProject>('/projects/import-from-registry', {
      method: 'POST',
      body,
    }),

  /** POST /projects/import-from-server: imports a server project. */
  importFromServer: (body: ImportFromServerRequest) =>
    request<CreatedProject>('/projects/import-from-server', {
      method: 'POST',
      body,
    }),

  /** GET /projects/default-path: where a project of that name would go. */
  defaultPath: (name: string, signal?: AbortSignal) =>
    request<ProjectPath>('/projects/default-path', {
      query: { name },
      signal,
    }),

  /** GET /projects/validate-name: refuses a name that is invalid or taken. */
  validateName: (query: ValidateNameQuery, signal?: AbortSignal) =>
    request<ValidatedName>('/projects/validate-name', { query, signal }),

  /** GET /projects/{id}: one project. */
  get: (id: string, signal?: AbortSignal) =>
    request<ProjectDetailResponse>(apiPath('/projects/{id}', { id }), {
      signal,
    }),

  /**
   * DELETE /projects/{id}: deletes the project's records, and with
   * deleteFiles its directory too, in a job (then the answer carries it).
   * Without deleteFiles it answers 204 and null is returned.
   */
  remove: async (id: string, deleteFiles = false) =>
    (await request<JobResponse | undefined>(apiPath('/projects/{id}', { id }), {
      method: 'DELETE',
      query: deleteFiles ? { delete_files: true } : undefined,
    })) ?? null,

  /** PATCH /projects/{id}: renames the project. */
  rename: (id: string, body: RenameProjectRequest) =>
    request<RenamedProject>(apiPath('/projects/{id}', { id }), {
      method: 'PATCH',
      body,
    }),

  /** POST /projects/{id}/install: installs a version, in a job. */
  install: (id: string, body: InstallRequest = {}) =>
    request<JobResponse>(apiPath('/projects/{id}/install', { id }), {
      method: 'POST',
      body,
    }),

  /** POST /projects/{id}/uninstall: uninstalls the project, in a job. */
  uninstall: (id: string) =>
    request<JobResponse>(apiPath('/projects/{id}/uninstall', { id }), {
      method: 'POST',
    }),

  /** GET /projects/{id}/server-links: the project's links to server projects. */
  serverLinks: (id: string, signal?: AbortSignal) =>
    request<ServerLinkList>(apiPath('/projects/{id}/server-links', { id }), {
      signal,
    }),

  /** DELETE /projects/{id}/server-links/{link_id}: unlinks the project. */
  removeServerLink: (id: string, linkId: string) =>
    request<void>(
      apiPath('/projects/{id}/server-links/{link_id}', {
        id,
        link_id: linkId,
      }),
      { method: 'DELETE' },
    ),

  /** GET /projects/{id}/working-copy: the directory against the installed version. */
  workingCopy: (id: string, signal?: AbortSignal) =>
    request<WorkingCopy>(apiPath('/projects/{id}/working-copy', { id }), {
      signal,
    }),

  /** POST /projects/{id}/working-copy/record: records the directory as a version. */
  recordWorkingCopy: (id: string, body: RecordWorkingCopyRequest) =>
    request<RecordedVersion>(
      apiPath('/projects/{id}/working-copy/record', { id }),
      { method: 'POST', body },
    ),
};
