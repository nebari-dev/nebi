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
import { LATEST_TAG, tagProblem } from '../manifest';

interface TagsFieldProps {
  value: string[];
  onChange: (tags: string[]) => void;
  /** A refusal of the API for the tags, shown under the field. */
  error?: string | null;
  inputRef?: Ref<HTMLInputElement>;
}

/**
 * The first version's tags: chips in a combobox that takes any tag typed
 * in (Enter, or Tab). latest is always there and cannot be taken out: the
 * first version is the newest, and the API sets latest itself.
 */
export function TagsField({
  value,
  onChange,
  error,
  inputRef,
}: TagsFieldProps) {
  const [input, setInput] = useState('');
  const typed = input.trim();
  const lower = typed.toLowerCase();
  const known = [...new Set([LATEST_TAG, ...value])];
  const added = typed && !known.includes(typed) ? [typed] : [];
  const items = [
    ...known.filter((t) => !lower || t.toLowerCase().includes(lower)),
    ...added,
  ];
  const keepLatest = (tags: string[]) =>
    tags.includes(LATEST_TAG)
      ? tags
      : [LATEST_TAG, ...tags.filter((t) => t !== LATEST_TAG)];
  const problems = value
    .filter((t) => t !== LATEST_TAG)
    .map(tagProblem)
    .filter((p): p is string => !!p);
  return (
    <Field
      invalid={problems.length > 0 || !!error}
      className="w-full min-w-0 gap-1"
    >
      <FieldLabel className="text-foreground">Tags (optional)</FieldLabel>
      <Combobox
        multiple
        items={items}
        filter={null}
        autoHighlight
        value={value}
        onValueChange={(next: string[]) => {
          onChange(keepLatest(next));
          setInput('');
        }}
        inputValue={input}
        onInputValueChange={setInput}
      >
        <ComboboxChips>
          <ComboboxValue>
            {(chosen: string[]) =>
              chosen.map((t) => (
                <ComboboxChip
                  key={t}
                  removable={t !== LATEST_TAG}
                  className={cn(
                    t !== LATEST_TAG &&
                      tagProblem(t) &&
                      'border-destructive-foreground text-destructive-foreground',
                  )}
                >
                  {t}
                </ComboboxChip>
              ))
            }
          </ComboboxValue>
          <ComboboxInput
            ref={inputRef}
            placeholder="Add a tag"
            onKeyDown={(event) => {
              if (event.key === 'Tab' && !event.shiftKey && typed) {
                event.preventDefault();
                if (!value.includes(typed)) onChange([...value, typed]);
                setInput('');
              }
            }}
          />
        </ComboboxChips>
        {items.length > 0 && (
          <ComboboxContent>
            <ComboboxEmpty>Type a name and press Enter.</ComboboxEmpty>
            <ComboboxList>
              {(t: string) => (
                <ComboboxItem key={t} value={t}>
                  {added.includes(t) ? `Add “${t}”` : t}
                </ComboboxItem>
              )}
            </ComboboxList>
          </ComboboxContent>
        )}
      </Combobox>
      {problems.map((p) => (
        <FieldError key={p} match className="text-xs">
          {p}
        </FieldError>
      ))}
      {error && (
        <FieldError match className="text-xs">
          {error}
        </FieldError>
      )}
      <FieldDescription>
        A tag stays with this version until a newer version uses the same tag.
        latest does this automatically.
      </FieldDescription>
    </Field>
  );
}
