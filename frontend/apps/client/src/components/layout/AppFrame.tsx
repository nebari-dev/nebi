import { Toaster } from '@nebi/ui/components/ui/toast';
import { TooltipProvider } from '@nebi/ui/components/ui/tooltip';
import { type ReactNode, Suspense, useEffect, useRef } from 'react';
import { Outlet, useLocation } from 'react-router-dom';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { JobToasts } from '@/components/jobs/JobToasts';
import { PageLoading } from '@/components/QueryState';
import { PageTour } from '@/features/tour/PageTour';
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
  const page = useRef<HTMLDivElement>(null);
  // A new page starts at the top, as in the prototype.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs on each new page.
  useEffect(() => {
    page.current?.scrollTo?.(0, 0);
  }, [pathname]);
  return (
    <TooltipProvider>
      <div className="flex h-dvh flex-col overflow-hidden bg-canvas">
        <div className="shrink-0">
          <AppHeader />
        </div>
        <div
          ref={page}
          data-slot="page-scroller"
          className="flex min-h-0 flex-1 flex-col overflow-y-auto"
        >
          {/* A new page starts without the error of the last one. */}
          <ErrorBoundary key={pathname}>
            <Suspense fallback={<PageLoading />}>
              {children ?? <Outlet />}
            </Suspense>
          </ErrorBoundary>
        </div>
        <JobToasts />
        <PageTour />
        <Toaster />
      </div>
    </TooltipProvider>
  );
}
