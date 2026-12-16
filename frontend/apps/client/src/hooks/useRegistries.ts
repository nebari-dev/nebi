// Registries. The pattern is described in useProjects.ts.

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type {
  AddRegistryRequest,
  InspectBundleQuery,
  UpdateRegistryRequest,
} from '@/api/registries';
import { registriesApi } from '@/api/registries';

const registryKeys = {
  all: ['registries'] as const,
  list: () => [...registryKeys.all, 'list'] as const,
  repositories: (id: string) =>
    [...registryKeys.all, 'repositories', id] as const,
  tags: (id: string, repository: string) =>
    [...registryKeys.all, 'tags', id, repository] as const,
  bundle: (query: InspectBundleQuery) =>
    [...registryKeys.all, 'bundle', query] as const,
};

/** GET /registries. */
export function useRegistries() {
  return useQuery({
    queryKey: registryKeys.list(),
    queryFn: ({ signal }) => registriesApi.list(signal),
  });
}

/** GET /registries/{id}/repositories. */
export function useRepositories(id: string, enabled = true) {
  return useQuery({
    queryKey: registryKeys.repositories(id),
    queryFn: ({ signal }) => registriesApi.repositories(id, signal),
    enabled,
  });
}

/** GET /registries/{id}/tags of a repository. */
export function useRepositoryTags(id: string, repository: string) {
  return useQuery({
    queryKey: registryKeys.tags(id, repository),
    queryFn: ({ signal }) => registriesApi.tags(id, repository, signal),
    enabled: repository !== '',
  });
}

/** GET /registry-bundles/inspect. */
export function useInspectBundle(query: InspectBundleQuery, enabled = true) {
  return useQuery({
    queryKey: registryKeys.bundle(query),
    queryFn: ({ signal }) => registriesApi.inspectBundle(query, signal),
    enabled: enabled && !!query.reference,
    retry: false,
  });
}

function useInvalidateRegistries() {
  const queryClient = useQueryClient();
  return () => queryClient.invalidateQueries({ queryKey: registryKeys.all });
}

/**
 * POST /registries. The password or token is read from secret() when the
 * call runs and is not a variable of the mutation, so the query client
 * never holds it (the pattern of useConnectWithToken).
 */
export function useAddRegistry(secret: () => string | undefined) {
  const onSuccess = useInvalidateRegistries();
  return useMutation({
    mutationFn: (body: Omit<AddRegistryRequest, 'secret'>) =>
      registriesApi.add({ ...body, secret: secret() }),
    onSuccess,
  });
}

/**
 * PATCH /registries/{id}. As in useAddRegistry, the new password or token
 * is read from secret() when the call runs: a value replaces the saved
 * one, '' removes it, and undefined leaves it.
 */
export function useUpdateRegistry(
  id: string,
  secret: () => string | undefined,
) {
  const onSuccess = useInvalidateRegistries();
  return useMutation({
    mutationFn: (body: Omit<UpdateRegistryRequest, 'secret'>) =>
      registriesApi.update(id, { ...body, secret: secret() }),
    onSuccess,
  });
}

/** DELETE /registries/{id}. */
export function useRemoveRegistry() {
  const onSuccess = useInvalidateRegistries();
  return useMutation({
    mutationFn: (id: string) => registriesApi.remove(id),
    onSuccess,
  });
}

/** POST /registries/{id}/check. */
export function useCheckRegistry() {
  return useMutation({
    mutationFn: (id: string) => registriesApi.check(id),
  });
}
