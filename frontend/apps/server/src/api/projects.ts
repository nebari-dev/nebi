import { request } from './http';
import type { components, operations } from './schema.gen';

export type Project = components['schemas']['Project'];
export type ProjectPage =
  operations['listProjects']['responses'][200]['content']['application/json'];
export type ListProjectsQuery = NonNullable<
  operations['listProjects']['parameters']['query']
>;

export const projectsApi = {
  /** One page of the projects the caller can view. */
  list: (query: ListProjectsQuery = {}, signal?: AbortSignal) =>
    request<ProjectPage>('/projects', { query, signal }),
};
