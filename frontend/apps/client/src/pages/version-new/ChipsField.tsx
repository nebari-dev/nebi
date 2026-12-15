// A field of chips with a combobox, as the prototype's Platforms and Tags
// (screens/c16-create-new-version): the chosen values as chips with a
// remove button each, an input that filters the options and offers to add
// what was typed ("Add “x”"), and the list in a popup. Built on Base UI's
// Combobox, which @nebi/ui does not wrap yet.
import { Combobox } from '@base-ui/react/combobox';
import { badgeVariants } from '@nebi/ui/components/ui/badge';
import { cn } from '@nebi/ui/lib/utils';
import { ChevronsUpDown, X } from 'lucide-react';
import { useState } from 'react';

const FIELD =
  'group/combobox relative flex min-h-8 w-full flex-wrap items-center gap-2 rounded-md border border-input bg-background px-3 py-1.5 text-foreground text-sm shadow-xs outline-none hover:border-border-strong has-focus-visible:border-ring has-focus-visible:ring-2 has-focus-visible:ring-ring data-popup-open:border-ring data-popup-open:ring-2 data-popup-open:ring-ring has-aria-invalid:border-destructive-foreground has-aria-invalid:ring-2 has-aria-invalid:ring-destructive-foreground';

interface ChipsFieldProps {
  id: string;
  label: string;
  values: string[];
  onChange: (values: string[]) => void;
  /** The options offered besides the values. */
  options: string[];
  /** How a value reads on its chip and in the list. */
  labelOf?: (value: string) => string;
  /** The value a typed text adds, or null when it can't be added. */
  custom: (typed: string) => string | null;
  placeholder?: string;
  /** Shown in the popup when nothing matches. */
  emptyText: string;
  description?: string;
  error?: string | null;
}

export function ChipsField({
  id,
  label,
  values,
  onChange,
  options,
  labelOf = (v) => v,
  custom,
  placeholder,
  emptyText,
  description,
  error,
}: ChipsFieldProps) {
  const [input, setInput] = useState('');
  const q = input.trim().toLowerCase();
  const all = [...new Set([...options, ...values])];
  const typed = custom(input.trim());
  const extra = typed && !all.includes(typed) ? [typed] : [];
  const items = [
    ...all.filter((v) => !q || labelOf(v).toLowerCase().includes(q)),
    ...extra,
  ];
  const helpId = `${id}-help`;
  return (
    <div className="flex w-full min-w-0 flex-col gap-1">
      <label htmlFor={id} className="font-medium text-foreground text-sm">
        {label}
      </label>
      <Combobox.Root
        multiple
        items={items}
        filter={null}
        autoHighlight
        value={values}
        onValueChange={(next) => {
          onChange(next as string[]);
          setInput('');
        }}
        inputValue={input}
        onInputValueChange={setInput}
        itemToStringLabel={(v) => labelOf(v as string)}
      >
        <Combobox.InputGroup className={FIELD}>
          <Combobox.Chips className="flex min-w-0 flex-1 flex-wrap items-center gap-1">
            <Combobox.Value>
              {(chosen: string[]) =>
                chosen.map((v) => (
                  <Combobox.Chip
                    key={v}
                    className={cn(
                      badgeVariants({ variant: 'outline' }),
                      'cursor-default pr-1 outline-none focus-visible:ring-2 focus-visible:ring-ring',
                    )}
                  >
                    {labelOf(v)}
                    <Combobox.ChipRemove
                      aria-label={`Remove ${labelOf(v)}`}
                      className="flex size-3 shrink-0 cursor-pointer items-center justify-center rounded-full text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                    >
                      <X aria-hidden="true" />
                    </Combobox.ChipRemove>
                  </Combobox.Chip>
                ))
              }
            </Combobox.Value>
            <Combobox.Input
              id={id}
              placeholder={values.length ? undefined : placeholder}
              aria-invalid={error ? true : undefined}
              aria-describedby={helpId}
              className="min-w-16 flex-1 bg-transparent text-foreground outline-none placeholder:text-muted-foreground"
            />
          </Combobox.Chips>
          <Combobox.Trigger
            aria-label={label}
            tabIndex={-1}
            className="flex size-5 shrink-0 items-center justify-center rounded-sm text-muted-foreground outline-none hover:text-foreground"
          >
            <ChevronsUpDown aria-hidden="true" className="size-4" />
          </Combobox.Trigger>
        </Combobox.InputGroup>
        <Combobox.Portal>
          <Combobox.Positioner sideOffset={4} className="isolate z-50">
            <Combobox.Popup className="relative isolate z-50 max-h-(--available-height) w-(--anchor-width) min-w-36 origin-(--transform-origin) overflow-y-auto rounded-lg bg-popover p-1 text-popover-foreground shadow-md ring-1 ring-foreground/10 data-[ending-style]:opacity-0 data-[starting-style]:opacity-0 motion-safe:transition-opacity motion-safe:duration-(--duration-base)">
              <Combobox.Empty className="px-3 py-5 text-center text-muted-foreground-strong text-sm empty:p-0">
                {emptyText}
              </Combobox.Empty>
              <Combobox.List className="scroll-py-1 outline-none">
                {(item: string) => (
                  <Combobox.Item
                    key={item}
                    value={item}
                    className="relative flex w-full cursor-default items-center gap-2 rounded-md px-1.5 py-1 text-sm outline-hidden select-none data-[highlighted]:bg-muted data-[selected]:font-medium"
                  >
                    {extra.includes(item) ? `Add “${item}”` : labelOf(item)}
                  </Combobox.Item>
                )}
              </Combobox.List>
            </Combobox.Popup>
          </Combobox.Positioner>
        </Combobox.Portal>
      </Combobox.Root>
      <p
        id={helpId}
        className={cn(
          'text-sm',
          error
            ? 'text-destructive-foreground text-xs'
            : 'text-muted-foreground',
        )}
      >
        {error ?? description}
      </p>
    </div>
  );
}
