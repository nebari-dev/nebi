// Publications of versions in registries: publish, the defaults of the
// publish form, a project's publications, unpublish and forget.
import { apiPath, request } from './http';
import type { BodyOf, ResponseOf } from './types';

export type PublicationList = ResponseOf<
  '/projects/{id}/publications',
  'get',
  200
>;
export type PublishRequest = BodyOf<
  '/projects/{id}/versions/{ref}/publish',
  'post'
>;
export type PublishDefaults = ResponseOf<
  '/projects/{id}/versions/{ref}/publish-defaults',
  'get',
  200
>;
type JobResponse = ResponseOf<'/publications/{id}/unpublish', 'post', 202>;

export const publicationsApi = {
  /** GET /projects/{id}/publications: the project's publications. */
  list: (projectId: string, signal?: AbortSignal) =>
    request<PublicationList>(
      apiPath('/projects/{id}/publications', { id: projectId }),
      { signal },
    ),

  /** POST /projects/{id}/versions/{ref}/publish: publishes a version, in a job. */
  publish: (projectId: string, ref: string, body: PublishRequest) =>
    request<JobResponse>(
      apiPath('/projects/{id}/versions/{ref}/publish', { id: projectId, ref }),
      { method: 'POST', body },
    ),

  /** GET /projects/{id}/versions/{ref}/publish-defaults: the form's defaults. */
  defaults: (projectId: string, ref: string, signal?: AbortSignal) =>
    request<PublishDefaults>(
      apiPath('/projects/{id}/versions/{ref}/publish-defaults', {
        id: projectId,
        ref,
      }),
      { signal },
    ),

  /** POST /publications/{id}/unpublish: deletes the tag in the registry, in a job. */
  unpublish: (id: string) =>
    request<JobResponse>(apiPath('/publications/{id}/unpublish', { id }), {
      method: 'POST',
    }),

  /** DELETE /publications/{id}: forgets a publication, leaving the registry. */
  forget: (id: string) =>
    request<void>(apiPath('/publications/{id}', { id }), { method: 'DELETE' }),
};
