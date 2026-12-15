// The text colour of each kind of change, as the prototype's compare screen
// has it: green for added, red for removed, amber for changed.
import type { Change } from './model';

export const CHANGE_TEXT: Record<Change, string> = {
  added: 'text-success-foreground',
  removed: 'text-destructive-foreground',
  changed: 'text-warning-foreground',
  same: 'text-muted-foreground',
};
