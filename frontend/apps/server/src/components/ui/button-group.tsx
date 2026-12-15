// Should move to packages/ui: the prototype's ButtonGroup (the @nebari
// registry's), which packages/ui does not have yet. The prototype's classes,
// horizontal only, which is all the server UI uses.
import { cn } from '@nebi/ui/lib/utils';
import type { ComponentProps } from 'react';

/** Buttons joined into one control, such as "Share" and its "…" menu. */
function ButtonGroup({ className, ...props }: ComponentProps<'fieldset'>) {
  return (
    <fieldset
      data-slot="button-group"
      data-orientation="horizontal"
      className={cn(
        'm-0 flex min-w-0 w-fit flex-row items-stretch border-0 p-0 *:focus-visible:relative *:focus-visible:z-10 [&>[data-slot]]:rounded-r-none [&>[data-slot]~[data-slot]]:-ml-px [&>[data-slot]~[data-slot]]:rounded-l-none [&>[data-slot]:not(:has(~[data-slot]))]:rounded-r-md',
        className,
      )}
      {...props}
    />
  );
}

/** The line between two buttons of a group. */
function ButtonGroupSeparator({ className, ...props }: ComponentProps<'hr'>) {
  return (
    <hr
      aria-orientation="vertical"
      data-slot="button-group-separator"
      data-orientation="vertical"
      className={cn(
        'relative my-px w-px shrink-0 self-stretch border-0 bg-border',
        className,
      )}
      {...props}
    />
  );
}

export { ButtonGroup, ButtonGroupSeparator };
