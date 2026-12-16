// Registries: list, add, update, remove, check, browse, and inspecting a
// bundle before importing it. One typed function per operation.
import { apiPath, request } from './http';
import type { BodyOf, QueryOf, ResponseOf, Schemas } from './types';

export type RegistryList = ResponseOf<'/registries', 'get', 200>;
export type Registry = ResponseOf<'/registries/{id}', 'get', 200>;
export type AddRegistryRequest = BodyOf<'/registries', 'post'>;
export type UpdateRegistryRequest = BodyOf<'/registries/{id}', 'patch'>;
export type RepositoryList = ResponseOf<
  '/registries/{id}/repositories',
  'get',
  200
>;
export type TagList = ResponseOf<'/registries/{id}/tags', 'get', 200>;
export type BundleInfo = ResponseOf<'/registry-bundles/inspect', 'get', 200>;
export type InspectBundleQuery = QueryOf<'/registry-bundles/inspect', 'get'>;
/** The details of an ambiguous_registry refusal of inspect and import. */
export type AmbiguousRegistryDetails = Schemas['api.AmbiguousRegistryDetails'];
export type RegistryCandidate = Schemas['api.RegistryCandidate'];

export const registriesApi = {
  /** GET /registries: the registries, and where their secrets are kept. */
  list: (signal?: AbortSignal) =>
    request<RegistryList>('/registries', { signal }),

  /** POST /registries: adds a registry. */
  add: (body: AddRegistryRequest) =>
    request<Registry>('/registries', { method: 'POST', body }),

  /** GET /registries/{id}: one registry. */
  get: (id: string, signal?: AbortSignal) =>
    request<Registry>(apiPath('/registries/{id}', { id }), { signal }),

  /** PATCH /registries/{id}: changes a registry. */
  update: (id: string, body: UpdateRegistryRequest) =>
    request<Registry>(apiPath('/registries/{id}', { id }), {
      method: 'PATCH',
      body,
    }),

  /** DELETE /registries/{id}: removes a registry. */
  remove: (id: string) =>
    request<void>(apiPath('/registries/{id}', { id }), { method: 'DELETE' }),

  /** POST /registries/{id}/check: signs in to the registry to check it. */
  check: (id: string) =>
    request<void>(apiPath('/registries/{id}/check', { id }), {
      method: 'POST',
    }),

  /** GET /registries/{id}/repositories: the registry's repositories. */
  repositories: (id: string, signal?: AbortSignal) =>
    request<RepositoryList>(apiPath('/registries/{id}/repositories', { id }), {
      signal,
    }),

  /** GET /registries/{id}/tags: the tags of one of its repositories. */
  tags: (id: string, repository: string, signal?: AbortSignal) =>
    request<TagList>(apiPath('/registries/{id}/tags', { id }), {
      query: { repository },
      signal,
    }),

  /** GET /registry-bundles/inspect: what a reference holds, before an import. */
  inspectBundle: (query: InspectBundleQuery, signal?: AbortSignal) =>
    request<BundleInfo>('/registry-bundles/inspect', { query, signal }),
};
