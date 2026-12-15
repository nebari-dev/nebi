// What the app keeps in the browser between visits: whether the page
// tour was seen, and the theme. Nothing else is stored, and never a token
// or other credential (assumption 14 of
// https://github.com/nebari-dev/nebi/issues/740).
import { THEME_STORAGE_KEY } from '@nebi/ui/lib/theme';

/** The theme's key; ThemeProvider and index.html read and write it. */
export const THEME_KEY = THEME_STORAGE_KEY;

const TOUR_SEEN_KEY = 'nebi:tourSeen';

function read(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return null;
  }
}

function write(key: string, value: string | null): void {
  try {
    if (value === null) window.localStorage.removeItem(key);
    else window.localStorage.setItem(key, value);
  } catch {
    // Storage is off: the preference lasts until the page closes.
  }
}

/** The pages whose tour was seen (part 10 of issue 740 adds the tours). */
export function tourSeen(page: string): boolean {
  return (read(TOUR_SEEN_KEY) ?? '').split(',').includes(page);
}

/** Marks a page's tour as seen. */
export function markTourSeen(page: string): void {
  const seen = new Set((read(TOUR_SEEN_KEY) ?? '').split(',').filter(Boolean));
  seen.add(page);
  write(TOUR_SEEN_KEY, [...seen].sort().join(','));
}

/** Forgets every tour seen, for "Take the page tour" again. */
export function resetTours(): void {
  write(TOUR_SEEN_KEY, null);
}
