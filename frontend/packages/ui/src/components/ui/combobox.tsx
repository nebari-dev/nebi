import { Combobox as ComboboxPrimitive } from '@base-ui/react/combobox';
import { CheckIcon, ChevronsUpDownIcon, XIcon } from 'lucide-react';
import { createContext, useContext } from 'react';
import { badgeVariants } from '@nebi/ui/components/ui/badge';
import { cn } from '@nebi/ui/lib/utils';

/**
 * Combobox: a text input with a list of options (Base UI `Combobox`). With
 * `multiple`, the chosen values show as chips inside the field
 * (`ComboboxChips`, `ComboboxValue`, `ComboboxChip`), as the platform and
 * tag pickers of the create form have them.
 */
const Combobox = ComboboxPrimitive.Root;

/** The chosen values, for rendering chips: `{(values) => …}`. */
const ComboboxValue = ComboboxPrimitive.Value;

/** Whether the input sits inside a `ComboboxChips` field. */
const InChipsContext = createContext(false);

const fieldClassName =
  'group/combobox relative flex min-h-8 w-full items-center gap-2 rounded-md border border-input bg-background px-3 py-1.5 text-foreground text-sm shadow-xs outline-none motion-safe:transition-[color,background-color,border-color,box-shadow] motion-safe:duration-(--duration-fast) motion-safe:ease-(--ease-standard) hover:border-border-strong has-focus-visible:border-ring has-focus-visible:ring-2 has-focus-visible:ring-ring has-focus-visible:hover:border-ring data-popup-open:border-ring data-popup-open:ring-2 data-popup-open:ring-ring data-popup-open:hover:border-ring data-disabled:cursor-not-allowed data-disabled:border-border data-disabled:bg-muted data-disabled:text-muted-foreground-strong has-disabled:cursor-not-allowed has-disabled:border-border has-disabled:bg-muted has-disabled:text-muted-foreground-strong has-aria-invalid:border-destructive-foreground has-aria-invalid:ring-2 has-aria-invalid:ring-destructive-foreground has-aria-invalid:hover:border-destructive-foreground has-aria-invalid:has-focus-visible:border-destructive-foreground has-aria-invalid:has-focus-visible:ring-destructive-foreground has-aria-invalid:data-popup-open:border-destructive-foreground has-aria-invalid:data-popup-open:ring-destructive-foreground';

const inputClassName =
  'min-w-0 flex-1 bg-transparent text-foreground outline-none placeholder:text-muted-foreground disabled:cursor-not-allowed disabled:text-muted-foreground-strong disabled:placeholder:text-muted-foreground-strong';

const iconButtonClassName =
  "flex size-[18px] shrink-0 cursor-pointer items-center justify-center rounded-sm text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:cursor-not-allowed group-data-disabled/combobox:text-muted-foreground-strong group-has-disabled/combobox:text-muted-foreground-strong [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-[18px]";

/** The button at the end of the field that opens the list. */
function ComboboxTrigger({
  className,
  children,
  ...props
}: ComboboxPrimitive.Trigger.Props) {
  return (
    <ComboboxPrimitive.Trigger
      data-slot="combobox-trigger"
      aria-label="Open options"
      tabIndex={-1}
      className={cn(iconButtonClassName, className)}
      {...props}
    >
      {children ?? (
        <ComboboxPrimitive.Icon
          data-slot="combobox-icon"
          className="flex items-center justify-center"
        >
          <ChevronsUpDownIcon />
        </ComboboxPrimitive.Icon>
      )}
    </ComboboxPrimitive.Trigger>
  );
}

/** The button that clears the chosen value. */
function ComboboxClear({
  className,
  children,
  ...props
}: ComboboxPrimitive.Clear.Props) {
  return (
    <ComboboxPrimitive.Clear
      data-slot="combobox-clear"
      aria-label="Clear selection"
      className={cn(iconButtonClassName, className)}
      {...props}
    >
      {children ?? <XIcon />}
    </ComboboxPrimitive.Clear>
  );
}

function ComboboxFieldActions({ clearable = false }: { clearable?: boolean }) {
  return (
    <>
      {clearable && <ComboboxClear />}
      <ComboboxTrigger
        className={cn(clearable && 'not-data-placeholder:hidden')}
      />
    </>
  );
}

type ComboboxFieldProps = {
  clearable?: boolean;
  /** Classes of the bordered field around the input. */
  fieldClassName?: string;
};

/**
 * The field of a multiple combobox: the chips, then the input, then the
 * trigger. Put `ComboboxValue` (rendering `ComboboxChip`s) and
 * `ComboboxInput` inside.
 */
function ComboboxChips({
  className,
  clearable,
  fieldClassName: outerClassName,
  children,
  ...props
}: ComboboxPrimitive.Chips.Props & ComboboxFieldProps) {
  return (
    <InChipsContext.Provider value={true}>
      <ComboboxPrimitive.InputGroup
        data-slot="combobox-field"
        className={cn(fieldClassName, 'flex-wrap', outerClassName)}
      >
        <ComboboxPrimitive.Chips
          data-slot="combobox-chips"
          className={cn(
            'flex min-w-0 flex-1 flex-wrap items-center gap-1 *:data-[slot=combobox-input]:min-w-16',
            className,
          )}
          {...props}
        >
          {children}
        </ComboboxPrimitive.Chips>
        <ComboboxFieldActions clearable={clearable} />
      </ComboboxPrimitive.InputGroup>
    </InChipsContext.Provider>
  );
}

/**
 * One chosen value, as an outline badge with a remove button. Pass
 * `removable={false}` for a value that cannot be taken out.
 */
function ComboboxChip({
  className,
  children,
  removable = true,
  ...props
}: ComboboxPrimitive.Chip.Props & { removable?: boolean }) {
  return (
    <ComboboxPrimitive.Chip
      data-slot="combobox-chip"
      className={cn(
        badgeVariants({ variant: 'outline' }),
        'cursor-default outline-none focus-visible:ring-2 focus-visible:ring-ring',
        removable && 'pr-1',
        className,
      )}
      {...props}
    >
      {children}
      {removable && (
        <ComboboxChipRemove
          aria-label={
            typeof children === 'string' ? `Remove ${children}` : 'Remove'
          }
        />
      )}
    </ComboboxPrimitive.Chip>
  );
}

function ComboboxChipRemove({
  className,
  children,
  ...props
}: ComboboxPrimitive.ChipRemove.Props) {
  return (
    <ComboboxPrimitive.ChipRemove
      data-slot="combobox-chip-remove"
      aria-label="Remove"
      className={cn(
        'flex size-3 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring',
        className,
      )}
      {...props}
    >
      {children ?? <XIcon />}
    </ComboboxPrimitive.ChipRemove>
  );
}

/**
 * The text input. Inside `ComboboxChips` it is bare; on its own it gets the
 * bordered field and the trigger.
 */
function ComboboxInput({
  className,
  clearable,
  fieldClassName: outerClassName,
  ...props
}: ComboboxPrimitive.Input.Props & ComboboxFieldProps) {
  const inChips = useContext(InChipsContext);
  const input = (
    <ComboboxPrimitive.Input
      data-slot="combobox-input"
      className={cn(inputClassName, className)}
      {...props}
    />
  );
  if (inChips) return input;
  return (
    <ComboboxPrimitive.InputGroup
      data-slot="combobox-field"
      className={cn(fieldClassName, outerClassName)}
    >
      {input}
      <ComboboxFieldActions clearable={clearable} />
    </ComboboxPrimitive.InputGroup>
  );
}

/** The popup with the list, positioned under the field. */
function ComboboxContent({
  className,
  children,
  side = 'bottom',
  sideOffset = 4,
  align = 'center',
  alignOffset = 0,
  ...props
}: ComboboxPrimitive.Popup.Props &
  Pick<
    ComboboxPrimitive.Positioner.Props,
    'side' | 'sideOffset' | 'align' | 'alignOffset'
  >) {
  return (
    <ComboboxPrimitive.Portal>
      <ComboboxPrimitive.Positioner
        side={side}
        sideOffset={sideOffset}
        align={align}
        alignOffset={alignOffset}
        className="isolate z-50"
      >
        <ComboboxPrimitive.Popup
          data-slot="combobox-content"
          className={cn(
            'relative isolate z-50 max-h-(--available-height) w-(--anchor-width) min-w-36 origin-(--transform-origin) overflow-x-hidden overflow-y-auto rounded-lg bg-popover p-1 text-popover-foreground opacity-100 shadow-md ring-1 ring-foreground/10 data-[starting-style]:translate-y-1 data-[starting-style]:opacity-0 data-[ending-style]:translate-y-1 data-[ending-style]:opacity-0 motion-safe:transition-[opacity,transform] motion-safe:duration-(--duration-base) motion-safe:ease-(--ease-emphasized)',
            className,
          )}
          {...props}
        >
          {children}
        </ComboboxPrimitive.Popup>
      </ComboboxPrimitive.Positioner>
    </ComboboxPrimitive.Portal>
  );
}

/** What the list says when nothing matches. */
function ComboboxEmpty({
  className,
  children = 'No results found.',
  ...props
}: ComboboxPrimitive.Empty.Props) {
  return (
    <ComboboxPrimitive.Empty
      data-slot="combobox-empty"
      className={cn(
        'px-3 py-5 text-center text-muted-foreground-strong text-sm empty:p-0',
        className,
      )}
      {...props}
    >
      {children}
    </ComboboxPrimitive.Empty>
  );
}

/** The list of options: `{(item) => <ComboboxItem …/>}`. */
function ComboboxList({ className, ...props }: ComboboxPrimitive.List.Props) {
  return (
    <ComboboxPrimitive.List
      data-slot="combobox-list"
      className={cn('scroll-py-1 outline-none', className)}
      {...props}
    />
  );
}

/** One option, with a check when chosen. */
function ComboboxItem({
  className,
  children,
  ...props
}: ComboboxPrimitive.Item.Props) {
  return (
    <ComboboxPrimitive.Item
      data-slot="combobox-item"
      className={cn(
        "relative flex w-full cursor-default items-center gap-2 rounded-md px-1.5 py-1 text-sm outline-hidden select-none not-data-[disabled]:data-[highlighted]:bg-muted not-data-[disabled]:data-[highlighted]:text-foreground data-[disabled]:cursor-not-allowed data-[disabled]:text-muted-foreground [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className,
      )}
      {...props}
    >
      <span className="flex min-w-0 flex-1 truncate">{children}</span>
      <ComboboxPrimitive.ItemIndicator
        data-slot="combobox-item-indicator"
        className="pointer-events-none flex size-4 shrink-0 items-center justify-center"
      >
        <CheckIcon />
      </ComboboxPrimitive.ItemIndicator>
    </ComboboxPrimitive.Item>
  );
}

export {
  Combobox,
  ComboboxChip,
  ComboboxChipRemove,
  ComboboxChips,
  ComboboxClear,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxTrigger,
  ComboboxValue,
};
