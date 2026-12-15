import { Toaster } from '@nebi/ui/components/ui/toast';
import { TooltipProvider } from '@nebi/ui/components/ui/tooltip';
import { type ReactNode, Suspense, useEffect } from 'react';
import { Outlet, useLocation } from 'react-router-dom';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { JobToasts } from '@/components/jobs/JobToasts';
import { PageLoading } from '@/components/QueryState';
import { PageTour } from '@/features/tour/PageTour';
import { AppHeader } from './AppHeader';

/**
 * The frame of every page: the top bar, then the page, which scrolls with
 * the window; the toasts of the watched jobs, in the "Notifications"
 * region, survive navigation. There is no banner in the frame: a page
 * shows what concerns it.
 */
export function AppFrame({ children }: { children?: ReactNode }) {
  const { pathname } = useLocation();
  // A new page starts at the top, as in the prototype.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs on each new page.
  useEffect(() => {
    window.scrollTo?.(0, 0);
  }, [pathname]);
  return (
    <TooltipProvider>
      <div className="flex min-h-screen flex-col bg-canvas">
        <AppHeader />
        {/* A new page starts without the error of the last one. */}
        <ErrorBoundary key={pathname}>
          <Suspense fallback={<PageLoading />}>
            {children ?? <Outlet />}
          </Suspense>
        </ErrorBoundary>
        <JobToasts />
        <PageTour />
        <Toaster />
      </div>
    </TooltipProvider>
  );
}
