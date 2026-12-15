// Small presentational pieces of the Server page, drawn as the prototype
// draws them: the split button of a row (button group), the tooltip that
// says why a control is disabled, and a label over a value.
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { cn } from '@nebi/ui/lib/utils';
import type { ComponentProps, ReactNode } from 'react';

/** The prototype's button group: buttons side by side, one outline. */
export function ButtonGroup({
  className,
  ...props
}: ComponentProps<'fieldset'>) {
  return (
    <fieldset
      data-slot="button-group"
      data-orientation="horizontal"
      className={cn(
        'm-0 flex w-fit min-w-0 flex-row items-stretch border-0 p-0 *:focus-visible:relative *:focus-visible:z-10 [&>[data-slot]:not(:has(~[data-slot]))]:rounded-r-md [&>[data-slot]]:rounded-r-none [&>[data-slot]~[data-slot]]:-ml-px [&>[data-slot]~[data-slot]]:rounded-l-none',
        className,
      )}
      {...props}
    />
  );
}

/** The line between the two buttons of a group. */
export function ButtonGroupSeparator() {
  return (
    <hr
      aria-orientation="vertical"
      data-slot="button-group-separator"
      data-orientation="vertical"
      className="relative my-px w-px shrink-0 self-stretch border-0 bg-border"
    />
  );
}

/**
 * Wraps a disabled control so that hovering or focusing it says why. With
 * no reason the control is shown as it is.
 */
export function DisabledReason({
  reason,
  children,
}: {
  reason?: string | null;
  children: ReactNode;
}) {
  if (!reason) return <>{children}</>;
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            // biome-ignore lint/a11y/noNoninteractiveTabindex: a disabled button takes no focus, so its reason needs a stop of its own.
            tabIndex={0}
            className="inline-flex rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
          />
        }
      >
        {children}
      </TooltipTrigger>
      <TooltipContent className="max-w-80">{reason}</TooltipContent>
    </Tooltip>
  );
}

/** "Connected to", "Signed in as", "Last synced": a label over its value. */
export function Fact({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-muted-foreground text-xs">{label}</dt>
      <dd className="flex h-6 items-center gap-1 text-foreground text-sm">
        {children}
      </dd>
    </div>
  );
}
