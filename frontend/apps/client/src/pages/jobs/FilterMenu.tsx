// A filter of the Jobs list, as the prototype has them: an outline button
// "Status: All" that opens a menu with one choice, a radio group headed by
// "All", and for the project filter a search box above the choices.
//
// The prototype puts that search box inside the menu, which a menu may not
// hold (axe aria-required-children). The searchable filter is a combobox
// instead, with the input inside its popup: it looks the same, the input
// keeps focus while the arrows move through the choices, and the list is a
// listbox the input controls.
import { Combobox } from '@base-ui/react/combobox';
import { Menu as MenuPrimitive } from '@base-ui/react/menu';
import { Button } from '@nebi/ui/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuPortal,
  DropdownMenuTrigger,
  dropdownMenuItemVariants,
} from '@nebi/ui/components/ui/dropdown-menu';
import { cn } from '@nebi/ui/lib/utils';
import { Check, ChevronDown, Search } from 'lucide-react';
import { type ReactNode, useState } from 'react';

export interface FilterOption {
  value: string;
  label: string;
}

/** The value of the "All" choice. */
export const ALL = 'all';

interface FilterMenuProps {
  /** The filter's name: "Status", "Job type", "Project". */
  label: string;
  /** The chosen value, or ALL. */
  value: string;
  options: FilterOption[];
  onChange: (value: string) => void;
  /** The label of the "All" choice in the menu. */
  allLabel?: string;
  /** Shows a search box over the choices. */
  searchable?: boolean;
}

// DropdownMenuContent's popup, for the combobox's popup to look the same.
const POPUP =
  'z-50 w-60 origin-(--transform-origin) rounded-md border border-border bg-popover p-1 text-popover-foreground shadow-md ring-1 ring-foreground/10 data-[starting-style]:translate-y-1 data-[starting-style]:opacity-0 data-[ending-style]:translate-y-1 data-[ending-style]:opacity-0 motion-safe:transition-[opacity,transform] motion-safe:duration-(--duration-base) motion-safe:ease-(--ease-emphasized)';

// Input's own field, without its wrapper (a combobox input renders alone).
const INPUT =
  'flex w-full rounded-md border border-input bg-background py-1.5 pr-9 pl-3 text-foreground text-sm outline-none placeholder:text-muted-foreground motion-safe:transition-[color,background-color,border-color,box-shadow] motion-safe:duration-(--duration-fast) motion-safe:ease-(--ease-standard) hover:border-border-strong focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring';

const CHECK =
  'pointer-events-none absolute right-1.5 inline-flex size-4 items-center justify-center';

export function FilterMenu(props: FilterMenuProps) {
  const { label, value, options } = props;
  const current =
    value === ALL
      ? 'All'
      : (options.find((o) => o.value === value)?.label ?? 'All');
  const name = `${label}: ${current}. Change filter`;
  const text = (
    <>
      {label}: {current}
      <ChevronDown aria-hidden="true" />
    </>
  );
  return props.searchable ? (
    <SearchableFilter {...props} name={name}>
      {text}
    </SearchableFilter>
  ) : (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger variant="outline" aria-label={name}>
        {text}
      </DropdownMenuTrigger>
      <DropdownMenuPortal>
        <DropdownMenuContent className="w-60">
          <MenuPrimitive.RadioGroup
            value={value}
            onValueChange={(next) => props.onChange(String(next))}
          >
            {[{ value: ALL, label: props.allLabel ?? 'All' }, ...options].map(
              (choice) => (
                <MenuPrimitive.RadioItem
                  key={choice.value}
                  value={choice.value}
                  closeOnClick
                  className={cn(dropdownMenuItemVariants(), 'pr-7')}
                >
                  <span className="flex-1 truncate">{choice.label}</span>
                  <MenuPrimitive.RadioItemIndicator className={CHECK}>
                    <Check className="size-4" aria-hidden="true" />
                  </MenuPrimitive.RadioItemIndicator>
                </MenuPrimitive.RadioItem>
              ),
            )}
          </MenuPrimitive.RadioGroup>
        </DropdownMenuContent>
      </DropdownMenuPortal>
    </DropdownMenu>
  );
}

function SearchableFilter({
  label,
  value,
  options,
  onChange,
  allLabel = 'All',
  name,
  children,
}: FilterMenuProps & { name: string; children: ReactNode }) {
  const [search, setSearch] = useState('');
  const query = search.trim().toLowerCase();
  const all = { value: ALL, label: allLabel };
  const items = [all, ...options];
  // "All" stays whatever is typed, as in the prototype.
  const shown = [
    all,
    ...options.filter((o) => o.label.toLowerCase().includes(query)),
  ];
  return (
    <Combobox.Root
      items={items}
      filteredItems={shown}
      value={items.find((item) => item.value === value) ?? all}
      onValueChange={(next) => {
        if (next) onChange((next as FilterOption).value);
      }}
      isItemEqualToValue={(a, b) => a.value === b.value}
      itemToStringLabel={(item) => (item as FilterOption).label}
      inputValue={search}
      onInputValueChange={setSearch}
      onOpenChange={(open) => {
        if (!open) setSearch('');
      }}
    >
      <Combobox.Trigger
        aria-label={name}
        render={<Button variant="outline" />}
        className="group data-[popup-open]:underline"
      >
        {children}
      </Combobox.Trigger>
      <Combobox.Portal>
        <Combobox.Positioner
          align="start"
          sideOffset={4}
          className="isolate z-50"
        >
          <Combobox.Popup aria-label={`${label} filter`} className={POPUP}>
            <div className="relative mb-1">
              <Combobox.Input
                placeholder="Search"
                aria-label={`Search ${label.toLowerCase()}s`}
                className={INPUT}
              />
              <Search
                className="pointer-events-none absolute top-1/2 right-3 size-[18px] -translate-y-1/2 text-muted-foreground"
                aria-hidden="true"
              />
            </div>
            <Combobox.List aria-label={`${label}s`}>
              {(choice: FilterOption) => (
                <Combobox.Item
                  key={choice.value}
                  value={choice}
                  className={cn(dropdownMenuItemVariants(), 'pr-7')}
                >
                  <span className="flex-1 truncate">{choice.label}</span>
                  <Combobox.ItemIndicator className={CHECK}>
                    <Check className="size-4" aria-hidden="true" />
                  </Combobox.ItemIndicator>
                </Combobox.Item>
              )}
            </Combobox.List>
            {shown.length === 1 && query ? (
              <p className="px-1.5 py-1 text-muted-foreground text-sm">
                No match
              </p>
            ) : null}
          </Combobox.Popup>
        </Combobox.Positioner>
      </Combobox.Portal>
    </Combobox.Root>
  );
}
