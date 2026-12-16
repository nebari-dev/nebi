// The saved registries, as a table in the style of the prototype's server
// project list: name, address, who signs in, whether a password is saved,
// and the row's actions as a split button (Test connection, then Edit and
// Remove in its menu).
import { Button } from '@nebi/ui/components/ui/button';
import { Dialog } from '@nebi/ui/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
  DropdownMenuTrigger,
} from '@nebi/ui/components/ui/dropdown-menu';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import { cn } from '@nebi/ui/lib/utils';
import { ChevronDown, Pencil, Trash2 } from 'lucide-react';
import { useRef, useState } from 'react';
import type { Registry } from '@/api/registries';
import { addressOf } from './address';
import { EditRegistryDialogContent } from './EditRegistryDialog';
import { useTestRegistry } from './hooks';
import { RemoveRegistryDialogContent } from './RemoveRegistryDialog';

export function RegistriesTable({ registries }: { registries: Registry[] }) {
  const { test, testing } = useTestRegistry();
  return (
    <Table aria-label="Registries">
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead>Name</TableHead>
          <TableHead>Address</TableHead>
          <TableHead>Username</TableHead>
          <TableHead>Password</TableHead>
          <TableHead className="w-0">Actions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {registries.map((registry) => (
          <TableRow key={registry.id}>
            <TableCell className="font-medium">{registry.name}</TableCell>
            <TableCell>
              <div className="flex flex-col">
                <span>{addressOf(registry)}</span>
                {registry.unpublish === 'unsupported' ? (
                  <span className="text-muted-foreground text-xs">
                    Doesn’t delete published content
                  </span>
                ) : null}
              </div>
            </TableCell>
            <TableCell>
              {registry.username ? (
                registry.username
              ) : (
                <span className="text-muted-foreground">Anonymous</span>
              )}
            </TableCell>
            <TableCell>
              {registry.has_secret ? (
                'Saved'
              ) : (
                <span className="text-muted-foreground">None</span>
              )}
            </TableCell>
            <TableCell>
              <RowActions
                registry={registry}
                testing={testing === registry.id}
                onTest={() => test(registry)}
              />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

// The prototype's button group: outline buttons joined, the menu's last.
const buttonGroupClassName =
  'm-0 flex w-fit min-w-0 items-stretch border-0 p-0 *:focus-visible:relative *:focus-visible:z-10 [&>[data-slot]]:rounded-r-none [&>[data-slot]~[data-slot]]:-ml-px [&>[data-slot]~[data-slot]]:rounded-l-none [&>[data-slot]:not(:has(~[data-slot]))]:rounded-r-md';

function RowActions({
  registry,
  testing,
  onTest,
}: {
  registry: Registry;
  testing: boolean;
  onTest: () => void;
}) {
  const [dialog, setDialog] = useState<'edit' | 'remove' | null>(null);
  const menuTrigger = useRef<HTMLButtonElement>(null);
  const close = (open: boolean) => {
    if (!open) setDialog(null);
  };
  return (
    <>
      <fieldset
        data-slot="button-group"
        aria-label={`Actions for ${registry.name}`}
        className={cn(buttonGroupClassName)}
      >
        <Button
          variant="outline"
          className="min-w-[132px]"
          loading={testing}
          loadingText="Testing…"
          onClick={onTest}
        >
          Test connection
        </Button>
        <DropdownMenu modal={false}>
          <DropdownMenuTrigger
            ref={menuTrigger}
            variant="outline"
            aria-label={`More actions for ${registry.name}`}
            className="size-8 px-0"
          >
            <ChevronDown aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuPortal>
            <DropdownMenuContent align="end">
              <DropdownMenuItem onClick={() => setDialog('edit')}>
                <Pencil aria-hidden="true" className="size-4" />
                Edit
              </DropdownMenuItem>
              <DropdownMenuItem
                variant="destructive"
                onClick={() => setDialog('remove')}
              >
                <Trash2 aria-hidden="true" className="size-4" />
                Remove
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenuPortal>
        </DropdownMenu>
      </fieldset>
      <Dialog open={dialog === 'edit'} onOpenChange={close}>
        <EditRegistryDialogContent
          registry={registry}
          finalFocus={menuTrigger}
          onDone={() => setDialog(null)}
        />
      </Dialog>
      <Dialog open={dialog === 'remove'} onOpenChange={close}>
        <RemoveRegistryDialogContent
          registry={registry}
          finalFocus={menuTrigger}
          onDone={() => setDialog(null)}
        />
      </Dialog>
    </>
  );
}
