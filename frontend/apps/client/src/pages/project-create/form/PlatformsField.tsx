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
import { type Ref, useState } from 'react';
import { isPlatformName, PLATFORM_NAMES, platformLabel } from '../manifest';

interface PlatformsFieldProps {
  /** This machine's platform, offered first and named so. */
  machine: string;
  value: string[];
  onChange: (platforms: string[]) => void;
  error?: string | null;
  description?: string;
  inputRef?: Ref<HTMLInputElement>;
}

/**
 * The platforms pixi solves for: chips in a combobox that offers this
 * machine's platform and the common ones, and takes any other pixi
 * platform name typed in.
 */
export function PlatformsField({
  machine,
  value,
  onChange,
  error,
  description = 'Your machine’s platform is added. For uncommon platforms, type pixi’s name (e.g. linux-ppc64le).',
  inputRef,
}: PlatformsFieldProps) {
  const [input, setInput] = useState('');
  const typed = input.trim().toLowerCase();
  const known = [
    machine,
    ...Object.keys(PLATFORM_NAMES).filter((p) => p !== machine),
  ];
  const others = value.filter((p) => !known.includes(p));
  const added =
    typed &&
    isPlatformName(typed) &&
    !known.includes(typed) &&
    !others.includes(typed)
      ? [typed]
      : [];
  const items = [
    ...[...known, ...others].filter(
      (p) => !typed || platformLabel(p, machine).toLowerCase().includes(typed),
    ),
    ...added,
  ];
  return (
    <Field invalid={!!error} className="w-full min-w-0 gap-1">
      <FieldLabel className="text-foreground">Platforms</FieldLabel>
      <Combobox
        multiple
        items={items}
        filter={null}
        autoHighlight
        value={value}
        onValueChange={(next: string[]) => {
          onChange(next);
          setInput('');
        }}
        inputValue={input}
        onInputValueChange={setInput}
        itemToStringLabel={(p: string) => platformLabel(p, machine)}
      >
        <ComboboxChips>
          <ComboboxValue>
            {(chosen: string[]) =>
              chosen.map((p) => (
                <ComboboxChip key={p}>{platformLabel(p, machine)}</ComboboxChip>
              ))
            }
          </ComboboxValue>
          <ComboboxInput
            ref={inputRef}
            placeholder={value.length ? '' : 'Add a platform'}
          />
        </ComboboxChips>
        <ComboboxContent>
          <ComboboxEmpty>
            No match. Type pixi’s name for it, e.g. linux-ppc64le.
          </ComboboxEmpty>
          <ComboboxList>
            {(p: string) => (
              <ComboboxItem key={p} value={p}>
                {added.includes(p) ? `Add “${p}”` : platformLabel(p, machine)}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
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
