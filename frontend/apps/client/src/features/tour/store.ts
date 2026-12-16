import { create } from 'zustand';
import { markTourSeen, tourSeen } from '@/lib/preferences';

/**
 * The tour that runs in this window, if any. Whether a tour was seen is a
 * preference (src/lib/preferences.ts); `seenChanges` only makes a component
 * that reads it render again when it changes.
 */
interface TourState {
  active: string | null;
  seenChanges: number;
  /** Starts a tour: from its prompt, or from Help. */
  start: (tour: string) => void;
  /** Ends the running tour; it counts as seen. */
  stop: () => void;
  /** Closes a tour's prompt without starting it; it counts as seen. */
  skip: (tour: string) => void;
}

export const useTourState = create<TourState>((set, get) => ({
  active: null,
  seenChanges: 0,
  start: (tour) => set({ active: tour }),
  stop: () => {
    const { active } = get();
    if (!active) return;
    markTourSeen(active);
    set((state) => ({ active: null, seenChanges: state.seenChanges + 1 }));
  },
  skip: (tour) => {
    markTourSeen(tour);
    set((state) => ({ seenChanges: state.seenChanges + 1 }));
  },
}));

/** Whether a tour was seen, read again when the window marks one seen. */
export function useTourSeen(tour: string | undefined): boolean {
  useTourState((state) => state.seenChanges);
  return tour ? tourSeen(tour) : true;
}
