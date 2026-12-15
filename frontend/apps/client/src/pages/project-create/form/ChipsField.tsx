// The one chips field of the create and new-version forms, as the
// prototype's Platforms and Tags (screens/c08, x06, x08, c16): the chosen
// values as chips, an input that filters the options and offers to add
// what was typed ("Add “x”"), and the list in a popup. Built on the
// Combobox of @nebi/ui, inside a Field, so the label, the description and
// the errors are wired to the input.
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
} from '@nebi/ui/components/ui/combobox';
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@nebi/ui/components/ui/field';
import { cn } from '@nebi/ui/lib/utils';
import { type Ref, useState } from 'react';

export interface ChipsFieldProps {
  label: string;
  values: string[];
  onChange: (values: string[]) => void;
  /** The values offered, in order, besides the chosen ones. */
  options: string[];
  /** How a value reads on its chip and in the list. */
  labelOf?: (value: string) => string;
  /** The value a typed text adds, or null when it can't be added. */
  custom: (typed: string) => string | null;
  /** Values that stay: their chips have no remove button. */
  fixed?: string[];
  /** Why a chosen value can't be used, or null: its chip is marked. */
  problemOf?: (value: string) => string | null;
  placeholder: string;
  /** Whether the placeholder stays once there are chips. */
  keepPlaceholder?: boolean;
  /** Shown in the popup when nothing matches. */
  emptyText: string;
  description: string;
  /** An error about the whole field, such as a refusal of the API. */
  error?: string | null;
  /** Tab adds what was typed, as Enter does. */
  addOnTab?: boolean;
  inputRef?: Ref<HTMLInputElement>;
}

export function ChipsField({
  label,
  values,
  onChange,
  options,
  labelOf = (value) => value,
  custom,
  fixed = [],
  problemOf,
  placeholder,
  keepPlaceholder,
  emptyText,
  description,
  error,
  addOnTab,
  inputRef,
}: ChipsFieldProps) {
  const [input, setInput] = useState('');
  const typed = input.trim();
  const query = typed.toLowerCase();
  const known = [...new Set([...options, ...values])];
  const typedValue = custom(typed);
  const added = typedValue && !known.includes(typedValue) ? [typedValue] : [];
  const items = [
    ...known.filter(
      (value) => !query || labelOf(value).toLowerCase().includes(query),
    ),
    ...added,
  ];
  const keepFixed = (next: string[]) => [
    ...fixed.filter((value) => values.includes(value) && !next.includes(value)),
    ...next,
  ];
  const problems = problemOf
    ? values.map(problemOf).filter((p): p is string => !!p)
    : [];
  return (
    <Field
      invalid={problems.length > 0 || !!error}
      className="w-full min-w-0 gap-1"
    >
      <FieldLabel className="text-foreground">{label}</FieldLabel>
      <Combobox
        multiple
        items={items}
        filter={null}
        autoHighlight
        value={values}
        onValueChange={(next: string[]) => {
          onChange(keepFixed(next));
          setInput('');
        }}
        inputValue={input}
        onInputValueChange={setInput}
        itemToStringLabel={(value: string) => labelOf(value)}
      >
        <ComboboxChips>
          <ComboboxValue>
            {(chosen: string[]) =>
              chosen.map((value) => (
                <ComboboxChip
                  key={value}
                  removable={!fixed.includes(value)}
                  className={cn(
                    problemOf?.(value) &&
                      'border-destructive-foreground text-destructive-foreground',
                  )}
                >
                  {labelOf(value)}
                </ComboboxChip>
              ))
            }
          </ComboboxValue>
          <ComboboxInput
            ref={inputRef}
            placeholder={keepPlaceholder || !values.length ? placeholder : ''}
            onKeyDown={
              addOnTab
                ? (event) => {
                    if (
                      event.key === 'Tab' &&
                      !event.shiftKey &&
                      typedValue &&
                      !values.includes(typedValue)
                    ) {
                      event.preventDefault();
                      onChange([...values, typedValue]);
                      setInput('');
                    }
                  }
                : undefined
            }
          />
        </ComboboxChips>
        {items.length > 0 || !addOnTab ? (
          <ComboboxContent>
            <ComboboxEmpty>{emptyText}</ComboboxEmpty>
            <ComboboxList>
              {(value: string) => (
                <ComboboxItem key={value} value={value}>
                  {added.includes(value) ? `Add “${value}”` : labelOf(value)}
                </ComboboxItem>
              )}
            </ComboboxList>
          </ComboboxContent>
        ) : null}
      </Combobox>
      {problems.map((problem) => (
        <FieldError key={problem} match className="text-xs">
          {problem}
        </FieldError>
      ))}
      {error ? (
        <FieldError match className="text-xs">
          {error}
        </FieldError>
      ) : (
        <FieldDescription>{description}</FieldDescription>
      )}
    </Field>
  );
}
