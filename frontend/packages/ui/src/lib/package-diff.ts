/**
 * The rows of the package diff table (components/package-diff-table) and
 * the colour of each kind of change, which the compare screen's summary
 * uses too.
 */

/** How a row of the table differs between the two sides. */
export type DiffChange = 'added' | 'removed' | 'changed' | 'same';

/** One side of a row: a package as that version has it. */
export interface DiffCell {
  /** The line number of the side, counting only the rows it has. */
  line?: number;
  name: string;
  kind: string;
  /** The version, or the requirement and the version, as text. */
  detail: string;
  /**
   * The download size to show after the detail: a number of bytes, null
   * for a size pixi.lock does not record, absent to show none.
   */
  size?: number | null;
}

/** A row of the table: a package on the base and on the to side. */
export interface DiffRow {
  key: string;
  change: DiffChange;
  /** For a changed resolved package: only its build differs. */
  buildOnly?: boolean;
  base: DiffCell | null;
  to: DiffCell | null;
}

/**
 * The text colour of each kind of change, as the prototype's compare
 * screen has it: green for added, red for removed, amber for changed.
 */
export const DIFF_CHANGE_TEXT: Record<DiffChange, string> = {
  added: 'text-success-foreground',
  removed: 'text-destructive-foreground',
  changed: 'text-warning-foreground',
  same: 'text-muted-foreground',
};
