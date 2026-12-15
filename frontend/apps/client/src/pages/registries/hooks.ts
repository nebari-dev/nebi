// The Registries page's writes beyond the shared ones: testing a registry
// with its answer as a toast.
import { toast } from '@nebi/ui/components/ui/toast';
import type { Registry } from '@/api/registries';
import { useCheckRegistry } from '@/hooks/useRegistries';
import { errorText } from '@/lib/errors';

/** POST /registries/{id}/check, saying how it went in a toast. */
export function useTestRegistry() {
  const check = useCheckRegistry();
  const test = (registry: Registry) =>
    check.mutate(registry.id ?? '', {
      onSuccess: () =>
        toast.add({
          type: 'success',
          title: `Connected to ${registry.host}`,
          description: registry.has_secret
            ? 'The registry accepted the saved credentials.'
            : 'The registry answered. With no password saved, only public repositories can be read.',
        }),
      onError: (error) =>
        toast.add({
          type: 'error',
          title: `Couldn’t connect to ${registry.host}`,
          description: errorText(error),
        }),
    });
  return { test, testing: check.isPending ? check.variables : undefined };
}
