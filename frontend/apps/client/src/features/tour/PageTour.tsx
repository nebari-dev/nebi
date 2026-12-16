// The page tour, mounted once in the frame. On the first visit to a page
// with a tour, once the page shows its first step's element, a prompt asks
// whether to take it ("New to Nebi projects?"); Skip, the close button or
// Escape mark it seen, as does the end of the tour. Help starts it again
// any time (src/components/layout/HelpMenu.tsx). The seen flag is a
// preference in local storage (assumption 41 of
// https://github.com/nebari-dev/nebi/issues/740). Leaving the page ends a
// running tour.
import { Button } from '@nebi/ui/components/ui/button';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@nebi/ui/components/ui/dialog';
import { useEffect, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { useTourSeen, useTourState } from './store';
import { TourSteps } from './TourSteps';
import { anchorOf, type Tour, tourFor } from './tours';

export function PageTour() {
  const { pathname } = useLocation();
  const tour = tourFor(pathname);
  const active = useTourState((s) => s.active);
  const stop = useTourState((s) => s.stop);
  const seen = useTourSeen(tour?.id);

  // A new page ends the tour that ran on the last one.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs on each new page.
  useEffect(() => () => useTourState.getState().stop(), [pathname]);

  if (!tour) return null;
  if (active === tour.id) {
    return <TourSteps key={pathname} steps={tour.steps} onClose={stop} />;
  }
  if (seen || active) return null;
  return <TourPrompt key={pathname} tour={tour} />;
}

/** The prompt of the first visit, once the page shows the tour's start. */
function TourPrompt({ tour }: { tour: Tour }) {
  const ready = useOnPage(tour);
  const start = useTourState((s) => s.start);
  const skip = useTourState((s) => s.skip);
  if (!ready) return null;
  return (
    <Dialog defaultOpen onOpenChange={(open) => !open && skip(tour.id)}>
      <DialogContent className="max-w-[400px]" finalFocus={false}>
        <DialogHeader>
          <DialogTitle>{tour.prompt.title}</DialogTitle>
          <DialogDescription>{tour.prompt.description}</DialogDescription>
        </DialogHeader>
        <p className="text-muted-foreground text-sm">{tour.prompt.note}</p>
        <DialogFooter>
          <DialogClose render={<Button variant="secondary" />}>
            Skip
          </DialogClose>
          <Button onClick={() => start(tour.id)}>Start tour</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/**
 * Whether the element of the tour's first step is on the page: a page
 * that loads its data shows it after the first render, and a page that
 * failed to load never does.
 */
function useOnPage(tour: Tour): boolean {
  const [ready, setReady] = useState(false);
  useEffect(() => {
    const first = tour.steps[0];
    if (!first) return;
    if (anchorOf(first)) {
      setReady(true);
      return;
    }
    const observer = new MutationObserver(() => {
      if (!anchorOf(first)) return;
      observer.disconnect();
      setReady(true);
    });
    observer.observe(document.body, { childList: true, subtree: true });
    return () => observer.disconnect();
  }, [tour]);
  return ready;
}
