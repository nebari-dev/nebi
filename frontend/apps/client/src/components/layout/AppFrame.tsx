import { Toaster } from '@nebi/ui/components/ui/toast';
import { TooltipProvider } from '@nebi/ui/components/ui/tooltip';
import { cn } from '@nebi/ui/lib/utils';
import { type ReactNode, Suspense, useEffect, useRef, useState } from 'react';
import { Outlet, useLocation } from 'react-router-dom';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { JobToasts } from '@/components/jobs/JobToasts';
import { PageLoading } from '@/components/QueryState';
import { PageTour } from '@/features/tour/PageTour';
import { usePageScroll } from '@/hooks/usePageScroll';
import { pageOf } from '@/lib/page';
import { AppHeader } from './AppHeader';

/**
 * The frame of every page: fixed to the viewport (or to the frame of the
 * page that embeds the app), with the top bar, which never scrolls away,
 * and the page under it, which scrolls inside the frame. The toasts of
 * the watched jobs, in the "Notifications" region, survive navigation.
 * There is no banner in the frame: a page shows what concerns it.
 */
export function AppFrame({ children }: { children?: ReactNode }) {
  const { pathname } = useLocation();
  const page = pageOf(pathname);
  // Set once the first page is up: that one does not ease in.
  const navigated = useRef(false);
  useEffect(() => {
    navigated.current = true;
  }, []);
  const scroller = useRef<HTMLDivElement>(null);
  const onScroll = usePageScroll(scroller, page);
  return (
    <TooltipProvider>
      <div className="flex h-dvh flex-col overflow-hidden bg-canvas">
        <div className="shrink-0">
          <AppHeader />
        </div>
        <div
          ref={scroller}
          onScroll={onScroll}
          data-slot="page-scroller"
          className="flex min-h-0 flex-1 flex-col overflow-y-auto"
        >
          {/* The router changes pages in a transition, and this boundary
              stays mounted across them, so the page on screen stays until
              the next one's code is there. Keyed by page, the boundary
              inside it would show its fallback each time, and React keeps
              a fallback on screen for 300 ms. */}
          <Suspense fallback={<PageLoading />}>
            {/* A new page starts without the error of the last one. */}
            <ErrorBoundary key={page} resetKey={pathname}>
              <PageEntrance animate={navigated.current}>
                {children ?? <Outlet />}
              </PageEntrance>
            </ErrorBoundary>
          </Suspense>
        </div>
        <JobToasts />
        <PageTour />
        <Toaster />
      </div>
    </TooltipProvider>
  );
}

/**
 * Eases a page in after a navigation, never on the first one of a load.
 * Decided when the page mounts, so it does not play later.
 */
function PageEntrance({
  animate,
  children,
}: {
  animate: boolean;
  children: ReactNode;
}) {
  const [entering] = useState(animate);
  return (
    <div
      className={cn(
        'flex min-h-0 flex-1 flex-col',
        entering && 'motion-safe:animate-fade-in',
      )}
    >
      {children}
    </div>
  );
}
