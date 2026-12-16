import type { Ref } from 'react';
import { LATEST_TAG, tagProblem } from '../manifest';
import { ChipsField } from './ChipsField';

interface TagsFieldProps {
  value: string[];
  onChange: (tags: string[]) => void;
  /** Tags the project already has, offered first. */
  suggestions?: string[];
  /** A refusal of the API for the tags, shown under the field. */
  error?: string | null;
  inputRef?: Ref<HTMLInputElement>;
}

/**
 * The tags of a new version, on the create and new-version forms: the
 * chips field, taking any tag typed in (Enter, or Tab). latest is there
 * from the start, as the prototype has it, and cannot be taken out: a new
 * version is the newest, and the API sets latest itself (assumption 35 of
 * https://github.com/nebari-dev/nebi/issues/740), so it is shown and never
 * sent.
 */
export function TagsField({
  value,
  onChange,
  suggestions = [],
  error,
  inputRef,
}: TagsFieldProps) {
  return (
    <ChipsField
      label="Tags (optional)"
      values={value}
      onChange={onChange}
      options={[LATEST_TAG, ...suggestions.filter((t) => t !== LATEST_TAG)]}
      custom={(typed) => typed || null}
      fixed={[LATEST_TAG]}
      problemOf={(tag) => (tag === LATEST_TAG ? null : tagProblem(tag))}
      placeholder="Add a tag"
      keepPlaceholder
      emptyText="Type a name and press Enter."
      description="A tag stays with this version until a newer version uses the same tag. latest does this automatically."
      error={error}
      addOnTab
      inputRef={inputRef}
    />
  );
}
