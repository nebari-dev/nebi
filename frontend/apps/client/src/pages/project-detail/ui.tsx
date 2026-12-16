// Small presentational pieces of the project page that the slots use too:
// a control with a tooltip, also when it is disabled (a disabled button
// gets no pointer events, so the tooltip sits on a focusable wrapper, as
// the prototype's "Delete version" does), and the avatar of a user.

import {
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
  Breadcrumb as BreadcrumbTrail,
} from '@nebi/ui/components/ui/breadcrumb';
import { Input } from '@nebi/ui/components/ui/input';
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@nebi/ui/components/ui/tooltip';
import { cn } from '@nebi/ui/lib/utils';
import { Search } from 'lucide-react';
import { Fragment, type ReactElement, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { initials } from './model';

/**
 * The breadcrumb of a project's pages, as the prototype's: links, then
 * the current page. Each item is [label, href]; the last has no href.
 * Built on the Breadcrumb parts of @nebi/ui.
 */
export function Breadcrumb({ items }: { items: [string, string?][] }) {
  return (
    <BreadcrumbTrail>
      <BreadcrumbList>
        {items.map(([label, href], i) => (
          <Fragment key={`${label}-${href ?? ''}`}>
            {i > 0 ? <BreadcrumbSeparator /> : null}
            <BreadcrumbItem className="min-w-0">
              {href ? (
                <BreadcrumbLink render={<Link to={href} />}>
                  {label}
                </BreadcrumbLink>
              ) : (
                <BreadcrumbPage className="truncate">{label}</BreadcrumbPage>
              )}
            </BreadcrumbItem>
          </Fragment>
        ))}
      </BreadcrumbList>
    </BreadcrumbTrail>
  );
}

/** A search box with the prototype's leading magnifier. */
export function SearchBox({
  label,
  value,
  onChange,
  className,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  className?: string;
}) {
  return (
    <div className={cn('relative', className)}>
      <Search
        aria-hidden="true"
        className="pointer-events-none absolute top-1/2 left-3 z-10 size-4 -translate-y-1/2 text-muted-foreground"
      />
      <Input
        type="search"
        aria-label={label}
        placeholder={label}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className="h-[34px] pl-9"
      />
    </div>
  );
}

interface WithTooltipProps {
  /** The tooltip; without it the control renders as it is. */
  tip?: ReactNode;
  /** Whether the control is disabled: the tooltip then wraps it. */
  disabled?: boolean;
  children: ReactElement;
}

/** A control with a tooltip, which also shows on a disabled control. */
export function WithTooltip({ tip, disabled, children }: WithTooltipProps) {
  if (!tip) return children;
  if (disabled) {
    return (
      <Tooltip>
        <TooltipTrigger
          render={
            <span
              // biome-ignore lint/a11y/noNoninteractiveTabindex: the reason a control is disabled must be reachable by keyboard.
              tabIndex={0}
              className="inline-flex rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          }
        >
          {children}
        </TooltipTrigger>
        <TooltipContent className="max-w-80">{tip}</TooltipContent>
      </Tooltip>
    );
  }
  return (
    <Tooltip>
      <TooltipTrigger render={children} />
      <TooltipContent className="max-w-80">{tip}</TooltipContent>
    </Tooltip>
  );
}

/** A user's initials in a small circle, with the name in a tooltip. */
export function Avatar({
  name,
  focusable,
  className,
}: {
  name: string | undefined;
  /** Focusable for its tooltip; not inside a row that is a link. */
  focusable?: boolean;
  className?: string;
}) {
  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <span
            role="img"
            aria-label={name}
            tabIndex={focusable ? 0 : undefined}
            className={cn(
              'flex size-5 shrink-0 select-none items-center justify-center overflow-hidden rounded-full border border-border bg-muted font-medium text-[11px] text-muted-foreground-strong leading-4 outline-none focus-visible:ring-2 focus-visible:ring-ring',
              className,
            )}
          />
        }
      >
        <span aria-hidden="true">{initials(name)}</span>
      </TooltipTrigger>
      <TooltipContent>{name}</TooltipContent>
    </Tooltip>
  );
}
