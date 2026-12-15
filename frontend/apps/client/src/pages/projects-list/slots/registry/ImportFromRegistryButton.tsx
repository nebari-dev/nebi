// Slot of part 6 of https://github.com/nebari-dev/nebi/issues/740
// (registries and publishing): the "Import from registry" entry point of
// the projects list's empty state, shown while connected to a server, as
// the prototype has it. Part 6 replaces this file with its import dialog;
// until then the button is there, disabled.

import { Button } from '@nebi/ui/components/ui/button';

export function ImportFromRegistryButton() {
  return (
    <Button variant="secondary" disabled>
      Import from registry
    </Button>
  );
}
