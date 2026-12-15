// The layout pieces of the create form, as the prototype has them: a
// section with its title and intro on the left and its fields on the
// right, and a field with its label, its hint or its error.

import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from '@nebi/ui/components/ui/field';
import type { ReactNode } from 'react';

/** The width of the form's content, centred in the page. */
export const FORM_WIDTH = 'mx-auto w-full max-w-[1080px]';

interface FormSectionProps {
  id: string;
  title: string;
  intro: string;
  children: ReactNode;
}

/** A section of the form: "Project", "Environment", "Packages"… */
export function FormSection({ id, title, intro, children }: FormSectionProps) {
  return (
    <section
      aria-labelledby={`${id}-heading`}
      className="grid grid-cols-[280px_minmax(0,1fr)] gap-12 border-border border-t py-6 first:border-t-0 max-[900px]:grid-cols-1 max-[900px]:gap-4"
    >
      <div className="flex flex-col gap-1">
        <h2
          id={`${id}-heading`}
          className="font-semibold text-base text-foreground"
        >
          {title}
        </h2>
        <p className="text-muted-foreground text-sm">{intro}</p>
      </div>
      <div className="flex min-w-0 flex-col gap-6">{children}</div>
    </section>
  );
}

interface FormFieldProps {
  label: string;
  /** The hint under the control; the error takes its place. */
  description?: ReactNode;
  error?: string | null;
  children: ReactNode;
}

/** A labelled control with its hint or, when invalid, its error. */
export function FormField({
  label,
  description,
  error,
  children,
}: FormFieldProps) {
  return (
    <Field invalid={!!error} className="w-full min-w-0 gap-1">
      <FieldLabel className="text-foreground">{label}</FieldLabel>
      {children}
      {error ? (
        <FieldError match className="text-xs">
          {error}
        </FieldError>
      ) : (
        description && <FieldDescription>{description}</FieldDescription>
      )}
    </Field>
  );
}
