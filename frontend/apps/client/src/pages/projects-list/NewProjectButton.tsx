// The "New project" split button of the page header, as the prototype has
// it: the button, and a chevron "More ways to create a project" with
// "Create from pixi.toml" and "Create from GUI". The create page (part 3
// of https://github.com/nebari-dev/nebi/issues/740) opens on its pixi.toml
// editor for ?mode=toml.

import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import { Button } from '@nebi/ui/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuPortal,
} from '@nebi/ui/components/ui/dropdown-menu';
import { cn } from '@nebi/ui/lib/utils';
import { ChevronDown, CodeXml, LayoutTemplate, Plus } from 'lucide-react';
import type { ComponentProps } from 'react';
import { Link } from 'react-router-dom';

// The prototype's ButtonGroup (the @nebari registry's), horizontal only.
// packages/ui does not have it yet; apps/server keeps the same copy.
function ButtonGroup({ className, ...props }: ComponentProps<'fieldset'>) {
  return (
    <fieldset
      data-slot="button-group"
      data-orientation="horizontal"
      className={cn(
        'm-0 flex w-fit min-w-0 flex-row items-stretch border-0 p-0 *:focus-visible:relative *:focus-visible:z-10 [&>[data-slot]:not(:has(~[data-slot]))]:rounded-r-md [&>[data-slot]]:rounded-r-none [&>[data-slot]~[data-slot]]:-ml-px [&>[data-slot]~[data-slot]]:rounded-l-none',
        className,
      )}
      {...props}
    />
  );
}

export function NewProjectButton() {
  return (
    <ButtonGroup aria-label="New project">
      <Button render={<Link to="/projects/new" />}>
        <Plus aria-hidden="true" />
        New project
      </Button>
      <hr
        aria-orientation="vertical"
        data-slot="button-group-separator"
        data-orientation="vertical"
        className="relative my-px w-px shrink-0 self-stretch border-0 bg-primary-foreground/40"
      />
      <DropdownMenu modal={false}>
        <MenuPrimitive.Trigger
          render={
            <Button size="icon" aria-label="More ways to create a project" />
          }
        >
          <ChevronDown aria-hidden="true" />
        </MenuPrimitive.Trigger>
        <DropdownMenuPortal>
          <DropdownMenuContent align="end">
            <DropdownMenuItem render={<Link to="/projects/new?mode=toml" />}>
              <CodeXml aria-hidden="true" />
              Create from pixi.toml
            </DropdownMenuItem>
            <DropdownMenuItem render={<Link to="/projects/new" />}>
              <LayoutTemplate aria-hidden="true" />
              Create from GUI
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenuPortal>
      </DropdownMenu>
    </ButtonGroup>
  );
}
