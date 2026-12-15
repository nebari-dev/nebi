// A labelled field of a registry form, as the prototype's dialogs set one:
// the label, the control, a hint under it, and in place of the hint the
// refusal that belongs to the field. The control gets its id, aria-invalid
// and aria-describedby from the render function.
import { type ReactNode, useId } from 'react';

export interface FieldControlProps {
  id: string;
  'aria-invalid': boolean | undefined;
  'aria-describedby': string | undefined;
}

interface FieldProps {
  label: ReactNode;
  /** A note under the control, such as "Optional". */
  hint?: ReactNode;
  /** The refusal about this field, in the error map's words. */
  error?: string;
  children: (control: FieldControlProps) => ReactNode;
}

export function Field({ label, hint, error, children }: FieldProps) {
  const id = useId();
  const noteId = `${id}-note`;
  const note = error ?? hint;
  return (
    <div className="flex flex-col gap-2">
      <label htmlFor={id} className="font-medium text-foreground text-sm">
        {label}
      </label>
      {children({
        id,
        'aria-invalid': error ? true : undefined,
        'aria-describedby': note ? noteId : undefined,
      })}
      {note ? (
        <p
          id={noteId}
          className={
            error
              ? 'text-destructive-foreground text-xs'
              : 'text-muted-foreground text-xs'
          }
        >
          {note}
        </p>
      ) : null}
    </div>
  );
}
