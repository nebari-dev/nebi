// A labelled form field as the prototype draws it, in its forms and its
// dialogs: the label, the control, then the error in place of the
// description. Built on the Field parts of ./ui/field. A control of the
// design system (Input) is wired to the label, the description and the
// error by the Field itself:
//
//   <FormField label="Project name" error={error}>
//     <Input value={name} onChange={…} />
//   </FormField>
//
// Any other control (a select, a combobox, a custom picker) takes the
// wiring from the render function instead:
//
//   <FormField label="Registry">
//     {(control) => <SelectTrigger {...control} />}
//   </FormField>

import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@nebi/ui/components/ui/field';
import { cn } from '@nebi/ui/lib/utils';
import { type ReactNode, useId } from 'react';

/** What the render function gives the control: its id and its wiring. */
export interface FormFieldControlProps {
  id: string;
  'aria-invalid': true | undefined;
  'aria-describedby': string | undefined;
}

interface FormFieldProps {
  label: ReactNode;
  /** The hint under the control; the error takes its place. */
  description?: ReactNode;
  /** The error about this field, in the error map's words. */
  error?: ReactNode;
  children: ReactNode | ((control: FormFieldControlProps) => ReactNode);
  className?: string;
}

export function FormField({
  label,
  description,
  error,
  children,
  className,
}: FormFieldProps) {
  const ownId = useId();
  const id = `${ownId}-control`;
  const helpId = `${ownId}-help`;
  const help = error || description;
  const rendered = typeof children === 'function';
  return (
    <Field invalid={!!error} className={cn('w-full min-w-0 gap-1', className)}>
      <FieldLabel
        className="text-foreground"
        {...(rendered ? { htmlFor: id } : {})}
      >
        {label}
      </FieldLabel>
      {rendered
        ? children({
            id,
            'aria-invalid': error ? true : undefined,
            'aria-describedby': help ? helpId : undefined,
          })
        : children}
      {error ? (
        <FieldError
          match
          className="text-xs"
          {...(rendered ? { id: helpId } : {})}
        >
          {error}
        </FieldError>
      ) : description ? (
        <FieldDescription {...(rendered ? { id: helpId } : {})}>
          {description}
        </FieldDescription>
      ) : null}
    </Field>
  );
}
