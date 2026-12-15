// The package diff table (assumption 29 of
// https://github.com/nebari-dev/nebi/issues/740), as the compare screen
// draws it (screens/c18-compare-versions, x25-compare-from-toolbar-v5): the
// base on the left and the to side on the right, each row a package with a
// line number, a change marker and its version in mono type; an added row
// is tinted green on its side, a removed one red, a changed one amber, and
// the side that lacks the package shows a dash. The requested packages use
// it with line numbers, as the prototype does; the resolved changes of a
// platform use it without, since only the packages that differ are listed.
// It draws the rows it is given: the app builds them from the API.
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@nebi/ui/components/ui/table';
import { formatBytes } from '@nebi/ui/lib/format-bytes';
import {
  DIFF_CHANGE_TEXT,
  type DiffCell,
  type DiffChange,
  type DiffRow,
} from '@nebi/ui/lib/package-diff';
import { cn } from '@nebi/ui/lib/utils';
import type { ReactNode } from 'react';

/** The dash of the side that lacks a package, as the prototype draws it. */
const DASH = '\u2014';

const MARKER: Record<DiffChange, string> = {
  added: '+',
  removed: '−',
  changed: '~',
  same: '',
};

const FILL: Record<DiffChange, string> = {
  added: 'bg-success',
  removed: 'bg-destructive',
  changed: 'bg-warning',
  same: 'bg-card',
};

interface PackageDiffTableProps {
  /** The table's accessible name. */
  label: string;
  baseTitle: string;
  toTitle: string;
  rows: DiffRow[];
  /** Line numbers per side, as the prototype's requested packages have. */
  lines?: boolean;
  /** What the body says when there is no row. */
  empty?: ReactNode;
}

export function PackageDiffTable({
  label,
  baseTitle,
  toTitle,
  rows,
  lines = true,
  empty,
}: PackageDiffTableProps) {
  const span = lines ? 3 : 2;
  return (
    <Table aria-label={label} className="table-fixed">
      <colgroup>
        {lines ? <col className="w-9" /> : null}
        <col className="w-6" />
        <col />
        <col className="w-10" />
        {lines ? <col className="w-9" /> : null}
        <col className="w-6" />
        <col />
      </colgroup>
      <TableHeader>
        <TableRow className="hover:bg-transparent">
          <TableHead colSpan={span} className="px-4 font-semibold text-base">
            <span className="block truncate">{baseTitle}</span>
          </TableHead>
          <TableHead aria-hidden="true" />
          <TableHead colSpan={span} className="px-4 font-semibold text-base">
            <span className="block truncate">{toTitle}</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.key} className="hover:bg-transparent">
            <Side
              cell={row.base}
              change={row.change}
              buildOnly={row.buildOnly}
              lines={lines}
            />
            <TableCell aria-hidden="true" className="h-auto bg-card p-0" />
            <Side
              cell={row.to}
              change={row.change}
              buildOnly={row.buildOnly}
              lines={lines}
            />
          </TableRow>
        ))}
        {rows.length === 0 && empty ? (
          <TableRow className="hover:bg-transparent">
            <TableCell
              colSpan={span * 2 + 1}
              className="h-20 text-center text-muted-foreground"
            >
              {empty}
            </TableCell>
          </TableRow>
        ) : null}
      </TableBody>
    </Table>
  );
}

function Side({
  cell,
  change,
  buildOnly,
  lines,
}: {
  cell: DiffCell | null;
  change: DiffChange;
  buildOnly?: boolean;
  lines: boolean;
}) {
  const fill = cell ? FILL[change] : 'bg-muted/40';
  const markerLabel =
    cell && change !== 'same'
      ? buildOnly
        ? 'changed, build only'
        : change
      : undefined;
  return (
    <>
      {lines ? (
        <TableCell className="h-auto border-border border-r bg-muted px-2 py-2.5 text-right align-top font-mono text-muted-foreground text-xs leading-4">
          {cell?.line}
        </TableCell>
      ) : null}
      <TableCell
        className={cn(
          'h-auto px-1 py-2.5 text-center align-top font-mono text-xs leading-4',
          fill,
          DIFF_CHANGE_TEXT[change],
        )}
        aria-label={markerLabel}
      >
        {cell ? MARKER[change] : null}
      </TableCell>
      <TableCell className={cn('h-auto py-2.5 pr-4 pl-2 font-mono', fill)}>
        {cell ? (
          <span className="flex items-center justify-between gap-4">
            <span className="truncate text-foreground text-sm leading-5">
              {cell.name}
              {cell.kind === 'pypi' ? (
                <span className="text-muted-foreground text-xs"> (pypi)</span>
              ) : null}
            </span>
            <span
              className={cn(
                'shrink-0 text-xs leading-4',
                DIFF_CHANGE_TEXT[change],
              )}
            >
              {cell.detail}
              {cell.size !== undefined ? <Size bytes={cell.size} /> : null}
            </span>
          </span>
        ) : (
          <span className="text-muted-foreground text-xs leading-4">
            {DASH}
          </span>
        )}
      </TableCell>
    </>
  );
}

/**
 * A package's download size after its version; one pixi.lock does not
 * record reads "size unknown", never 0 (https://github.com/nebari-dev/nebi/issues/736).
 */
function Size({ bytes }: { bytes: number | null }) {
  const known = formatBytes(bytes);
  return known ? (
    <> · {known}</>
  ) : (
    <>
      {' · '}
      <span title="pixi.lock doesn’t record this package’s size">
        size unknown
      </span>
    </>
  );
}
