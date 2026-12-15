// The breadcrumb over a job's title, "Jobs › Install “…” (c73e19a)", with
// the prototype's breadcrumb classes. Kept here until @nebi/ui has one.
import { ChevronRight } from 'lucide-react';
import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';

export function Breadcrumb({
  parent,
  to,
  children,
}: {
  parent: string;
  to: string;
  children: ReactNode;
}) {
  return (
    <nav aria-label="breadcrumb" data-slot="breadcrumb" className="min-w-0">
      <ol
        data-slot="breadcrumb-list"
        className="flex min-w-0 flex-nowrap items-center gap-1.5 whitespace-nowrap text-muted-foreground text-sm leading-5 sm:gap-2.5"
      >
        <li
          data-slot="breadcrumb-item"
          className="inline-flex items-center gap-1.5"
        >
          <Link
            to={to}
            data-slot="breadcrumb-link"
            className="rounded-[4px] underline-offset-4 outline-none hover:text-foreground hover:underline focus-visible:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background motion-safe:transition-[color,box-shadow] motion-safe:duration-(--duration-fast) motion-safe:ease-(--ease-standard)"
          >
            {parent}
          </Link>
        </li>
        <li
          aria-hidden="true"
          data-slot="breadcrumb-separator"
          role="presentation"
          className="flex items-center text-muted-foreground [&>svg]:size-4 [&>svg]:shrink-0"
        >
          <ChevronRight aria-hidden="true" />
        </li>
        <li
          data-slot="breadcrumb-item"
          className="inline-flex items-center gap-1.5"
        >
          <span
            aria-current="page"
            data-slot="breadcrumb-page"
            className="font-normal text-foreground"
          >
            {children}
          </span>
        </li>
      </ol>
    </nav>
  );
}
