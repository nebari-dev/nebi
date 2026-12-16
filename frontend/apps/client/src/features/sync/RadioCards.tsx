// The two radio cards of the sync dialogs ("Keep mine", "Use the
// server's"), as the prototype draws them: its radio group in the "box"
// variant (Base UI RadioGroup and Radio), a 16px ring that fills with the
// primary colour, the label in medium and the description muted under
// it, and the chosen card's border in the primary colour.
import { Radio } from '@base-ui/react/radio';
import { RadioGroup } from '@base-ui/react/radio-group';
import { cn } from '@nebi/ui/lib/utils';
import { type ReactNode, useId } from 'react';

export interface RadioCardOption<T extends string> {
  value: T;
  label: string;
  description: ReactNode;
}

export function RadioCards<T extends string>({
  label,
  value,
  onChange,
  options,
}: {
  /** The group's accessible name. */
  label: string;
  value: T;
  onChange: (value: T) => void;
  options: RadioCardOption<T>[];
}) {
  return (
    <RadioGroup
      aria-label={label}
      value={value}
      onValueChange={(next) => onChange(next as T)}
      className="grid w-full gap-3 rounded-sm"
      data-slot="radio-group"
    >
      {options.map((option) => (
        <RadioCard
          key={option.value}
          option={option}
          checked={option.value === value}
        />
      ))}
    </RadioGroup>
  );
}

function RadioCard<T extends string>({
  option,
  checked,
}: {
  option: RadioCardOption<T>;
  checked: boolean;
}) {
  const id = useId();
  return (
    <Radio.Root
      value={option.value}
      aria-labelledby={`${id}-label`}
      aria-describedby={`${id}-description`}
      data-slot="radio-group-item"
      data-variant="box"
      className={cn(
        'group/radio-group-item inline-flex w-full cursor-pointer select-none items-start gap-2 rounded-sm border border-border bg-background p-3 text-left text-foreground outline-none',
        'hover:border-border-strong hover:bg-muted focus-visible:border-2 focus-visible:border-ring active:border-border-strong active:bg-muted active:text-muted-foreground-strong',
        checked &&
          'border-primary [&_[data-slot=radio-group-target]]:fill-primary [&_[data-slot=radio-group-target]]:stroke-primary',
      )}
    >
      <svg
        aria-hidden="true"
        className="mt-0.5 size-4 shrink-0 overflow-visible text-primary-foreground"
        data-slot="radio-group-control"
        viewBox="0 0 16 16"
      >
        <circle
          className="fill-transparent stroke-border-strong"
          cx="8"
          cy="8"
          data-slot="radio-group-target"
          r="7.25"
          strokeWidth="1.5"
        />
        <Radio.Indicator
          keepMounted
          render={<g />}
          className={(state) => cn(!state.checked && 'invisible')}
        >
          <circle cx="8" cy="8" fill="currentColor" r="4" />
        </Radio.Indicator>
      </svg>
      <span className="flex flex-col items-start gap-0.5 overflow-hidden text-sm leading-5">
        <span
          id={`${id}-label`}
          className="font-medium group-hover/radio-group-item:underline group-active/radio-group-item:no-underline"
        >
          {option.label}
        </span>
        <span
          id={`${id}-description`}
          className="font-normal text-muted-foreground group-active/radio-group-item:text-muted-foreground-strong"
        >
          {option.description}
        </span>
      </span>
    </Radio.Root>
  );
}
