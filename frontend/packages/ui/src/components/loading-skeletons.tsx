// What stands in for content on its first load: the page's own headings and
// column names for real, and bars where the data goes. Each block is one
// status that names what is loading; the bars are hidden from assistive
// tech. They show only when the load takes a moment (delayed-appear).
import { Skeleton } from '@nebi/ui/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import { cn } from '@nebi/ui/lib/utils';
import type { ReactNode } from 'react';

interface LoadingRegionProps {
  /** What is loading, for screen readers: "Loading the projects". */
  label: string;
  className?: string;
  children: ReactNode;
}

/** The status around a placeholder of your own. */
export function LoadingRegion({
  label,
  className,
  children,
}: LoadingRegionProps) {
  return (
    <div
      role="status"
      aria-label={label}
      data-slot="loading-region"
      className={cn('delayed-appear', className)}
    >
      <div aria-hidden="true" className="contents">
        {children}
      </div>
    </div>
  );
}

// Bars of different lengths read as text; the same ones in each render.
const WIDTHS = ['w-3/4', 'w-1/2', 'w-2/3', 'w-2/5'];

interface TableSkeletonProps {
  label: string;
  /** The table's column names, and their width classes as the table has them. */
  columns: { label: string; className?: string }[];
  rows?: number;
  /** The table has a search box above it. */
  search?: boolean;
}

/** A table on its first load: its real header over rows of bars. */
export function TableSkeleton({
  label,
  columns,
  rows = 5,
  search,
}: TableSkeletonProps) {
  return (
    <LoadingRegion label={label} className="flex flex-col gap-5">
      {search ? <Skeleton className="h-[34px] w-80 rounded-md" /> : null}
      <Table>
        <TableHeader>
          <TableRow>
            {columns.map((column) => (
              <TableHead key={column.label} className={column.className}>
                {column.label}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {Array.from({ length: rows }, (_, row) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: the rows are all alike and never move.
            <TableRow key={row} className="hover:bg-transparent">
              {columns.map((column, i) => (
                <TableCell key={column.label} className="h-10 py-2">
                  <Skeleton className={WIDTHS[(row + i) % WIDTHS.length]} />
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </LoadingRegion>
  );
}

/** A detail page on its first load: its heading, a line under it, a block. */
export function DetailSkeleton({ label }: { label: string }) {
  return (
    <LoadingRegion label={label} className="flex flex-col gap-6">
      <Skeleton className="w-48" />
      <Skeleton className="h-9 w-80 max-w-full" />
      <Skeleton shape="block" className="h-64" />
    </LoadingRegion>
  );
}
