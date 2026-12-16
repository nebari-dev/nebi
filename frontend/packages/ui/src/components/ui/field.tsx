import { Field as FieldPrimitive } from '@base-ui/react/field';
import { cn } from '@nebi/ui/lib/utils';

/**
 * Field groups a label, a control, a description and an error, and wires
 * the control's accessible name and `aria-describedby` to them (Base UI
 * `Field`). `invalid` marks the control invalid, which the `Input`,
 * `Textarea` and `Combobox` show as a destructive outline.
 */
function Field({ className, ...props }: FieldPrimitive.Root.Props) {
  return (
    <FieldPrimitive.Root
      data-slot="field"
      className={cn('flex flex-col gap-1.5', className)}
      {...props}
    />
  );
}

/** The field's label. */
function FieldLabel({ className, ...props }: FieldPrimitive.Label.Props) {
  return (
    <FieldPrimitive.Label
      data-slot="field-label"
      className={cn(
        'font-medium text-sm data-[disabled]:cursor-not-allowed data-[disabled]:opacity-50',
        className,
      )}
      {...props}
    />
  );
}

/** A hint under the control, read with it by screen readers. */
function FieldDescription({
  className,
  ...props
}: FieldPrimitive.Description.Props) {
  return (
    <FieldPrimitive.Description
      data-slot="field-description"
      className={cn('text-muted-foreground text-sm', className)}
      {...props}
    />
  );
}

/**
 * The field's error. Pass `match` to show it whenever the field is
 * invalid, whatever the control's own validity says.
 */
function FieldError({ className, ...props }: FieldPrimitive.Error.Props) {
  return (
    <FieldPrimitive.Error
      data-slot="field-error"
      className={cn('text-destructive-foreground text-sm', className)}
      {...props}
    />
  );
}

export { Field, FieldDescription, FieldError, FieldLabel };
