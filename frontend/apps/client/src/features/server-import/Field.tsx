// A labelled form field as the prototype draws it: the label, the control,
// then the error in its place or the description. The control gets its
// id, its description and aria-invalid from here:
//
//   <Field label="Project name" error={error}>
//     {(control) => <Input {...control} value={name} onChange={…} />}
//   </Field>
import { cn } from '@nebi/ui/lib/utils';
import { type ReactNode, useId } from 'react';

export interface FieldControlProps {
  id: string;
  'aria-invalid': boolean;
  'aria-describedby': string | undefined;
}

interface FieldProps {
  label: string;
  description?: ReactNode;
  /** The error to show under the control; it replaces the description. */
  error?: string | null;
  children: (control: FieldControlProps) => ReactNode;
  className?: string;
}

export function Field({
  label,
  description,
  error,
  children,
  className,
}: FieldProps) {
  const ownId = useId();
  const id = `${ownId}-control`;
  const helpId = `${ownId}-help`;
  const help = error || description;
  return (
    <div
      data-slot="field"
      data-invalid={error ? '' : undefined}
      className={cn('flex w-full min-w-0 flex-col gap-1', className)}
    >
      <label
        data-slot="field-label"
        htmlFor={id}
        className="font-medium text-foreground text-sm"
      >
        {label}
      </label>
      {children({
        id,
        'aria-invalid': !!error,
        'aria-describedby': help ? helpId : undefined,
      })}
      {error ? (
        <p
          id={helpId}
          data-slot="field-error"
          className="text-destructive-foreground text-xs"
        >
          {error}
        </p>
      ) : description ? (
        <p
          id={helpId}
          data-slot="field-description"
          className="text-muted-foreground text-sm"
        >
          {description}
        </p>
      ) : null}
    </div>
  );
}
