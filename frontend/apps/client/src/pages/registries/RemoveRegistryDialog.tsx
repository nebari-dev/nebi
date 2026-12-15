// "Remove <name>?": DELETE /registries/{id}. Its saved credentials go
// with it; what was published to it stays in the registry, and the
// publications here keep their references (registry_id becomes null).

import { Banner } from '@nebi/ui/components/banner';
import { Button } from '@nebi/ui/components/ui/button';
import {
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { toast } from '@nebi/ui/components/ui/toast';
import { TriangleAlert } from 'lucide-react';
import type { RefObject } from 'react';
import type { Registry } from '@/api/registries';
import { useRemoveRegistry } from '@/hooks/useRegistries';
import { errorText } from '@/lib/errors';

export function RemoveRegistryDialogContent({
  registry,
  finalFocus,
  onDone,
}: {
  registry: Registry;
  finalFocus?: RefObject<HTMLElement | null>;
  onDone: () => void;
}) {
  return (
    <DialogContent finalFocus={finalFocus}>
      <RemoveRegistry registry={registry} onDone={onDone} />
    </DialogContent>
  );
}

// Mounted while the dialog is open, so each opening starts with no error.
function RemoveRegistry({
  registry,
  onDone,
}: {
  registry: Registry;
  onDone: () => void;
}) {
  const remove = useRemoveRegistry();
  return (
    <>
      <DialogHeader>
        <DialogTitle>{`Remove ${registry.name}?`}</DialogTitle>
        <DialogDescription>
          {registry.has_secret || registry.username
            ? 'Its saved username and password are deleted from this machine. '
            : ''}
          What was published to it stays in the registry, and versions keep
          showing where they were published.
        </DialogDescription>
      </DialogHeader>
      {remove.error ? (
        <Banner
          variant="destructive"
          icon={<TriangleAlert aria-hidden="true" />}
          title="The registry wasn’t removed"
          description={errorText(remove.error)}
        />
      ) : null}
      <DialogFooter>
        <DialogClose render={<Button variant="secondary" />}>
          Cancel
        </DialogClose>
        <Button
          variant="destructive"
          loading={remove.isPending}
          onClick={() =>
            remove.mutate(registry.id ?? '', {
              onSuccess: () => {
                toast.add({
                  type: 'default',
                  title: `${registry.name} removed`,
                  description: 'What was published to it stays there.',
                });
                onDone();
              },
            })
          }
        >
          Remove registry
        </Button>
      </DialogFooter>
    </>
  );
}
