import { request } from './http';
import type { components, operations } from './schema.gen';

export type Project = components['schemas']['Project'];
export type Subject = components['schemas']['Subject'];
export type Role = components['schemas']['Role'];
export type VersionRef = components['schemas']['VersionRef'];
export type ProjectPage =
  operations['listProjects']['responses'][200]['content']['application/json'];
export type ListProjectsQuery = NonNullable<
  operations['listProjects']['parameters']['query']
>;

/** The largest page GET /projects gives (its `limit` maximum). */
export const MAX_PAGE_SIZE = 500;

export const projectsApi = {
  /** One page of the projects the caller can view. */
  list: (query: ListProjectsQuery = {}, signal?: AbortSignal) =>
    request<ProjectPage>('/projects', { query, signal }),

  /**
   * Every project the caller can view: each page of GET /projects in turn,
   * following `next_cursor` until it is empty. The server UI searches and
   * sorts in the browser, so it needs them all
   * (https://github.com/nebari-dev/nebi/issues/742, assumption 42).
   */
  listAll: async (signal?: AbortSignal): Promise<Project[]> => {
    const projects: Project[] = [];
    let cursor: string | undefined;
    do {
      const page = await projectsApi.list(
        { limit: MAX_PAGE_SIZE, cursor },
        signal,
      );
      projects.push(...page.projects);
      cursor = page.next_cursor || undefined;
    } while (cursor);
    return projects;
  },

  /** Deletes the project for good. Needs Owner on it, or a server admin. */
  remove: (id: string) =>
    request<void>(`/projects/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};
