// What the app keeps in the browser between visits: whether the page
// tour was seen, and the theme (assumption 41 of
// https://github.com/nebari-dev/nebi/issues/740). Each origin has its own:
// the browser, the desktop window and a nebi-web on another port. Nothing
// else is stored, and never a token or other credential (assumption 14).
import { THEME_STORAGE_KEY } from '@nebi/ui/lib/theme';

/**
 * The theme's key; ThemeProvider and index.html read and write it. It holds
 * "light", "dark" or "system", as the prototype's theme menu stores them.
 */
export const THEME_KEY = THEME_STORAGE_KEY;

/** The tours seen, as a comma-separated list of tour IDs. */
export const TOUR_SEEN_KEY = 'nebi:tourSeen';

// When storage is off (private browsing, blocked storage) a preference
// lasts until the page closes.
const memory = new Map<string, string | null>();

function read(key: string): string | null {
  try {
    return window.localStorage.getItem(key);
  } catch {
    return memory.get(key) ?? null;
  }
}

function write(key: string, value: string | null): void {
  try {
    if (value === null) window.localStorage.removeItem(key);
    else window.localStorage.setItem(key, value);
    memory.delete(key);
  } catch {
    memory.set(key, value);
  }
}

function seenList(): string[] {
  return (read(TOUR_SEEN_KEY) ?? '').split(',').filter(Boolean);
}

/** Whether a page's tour was seen: started, skipped or closed. */
export function tourSeen(tour: string): boolean {
  return seenList().includes(tour);
}

/** Marks a page's tour as seen, so its prompt does not open again. */
export function markTourSeen(tour: string): void {
  const seen = new Set(seenList());
  if (seen.has(tour)) return;
  seen.add(tour);
  write(TOUR_SEEN_KEY, [...seen].sort().join(','));
}

/** Forgets every tour seen: each prompt opens again on its page. */
export function resetTours(): void {
  write(TOUR_SEEN_KEY, null);
}
