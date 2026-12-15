// The words of the error map that are about projects, said of a registry:
// POST and PATCH /registries answer name_taken for a registry's name.
import { ApiError } from '@/api/errors';
import { fieldError } from '@/lib/errors';

export const REGISTRY_NAME_TAKEN = 'A registry with that name already exists.';

/** fieldError, with name_taken said of a registry. */
export function registryFieldError(
  error: unknown,
  field: string,
): string | undefined {
  if (
    field === 'name' &&
    error instanceof ApiError &&
    error.code === 'name_taken'
  ) {
    return REGISTRY_NAME_TAKEN;
  }
  return fieldError(error, field);
}
