import { createToastManager, Toaster } from '@nebi/ui/components/ui/toast';
import { type QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { AuthProvider } from '@/auth/AuthProvider';
import { RequireCaller } from '@/auth/RequireCaller';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { AppFrame } from '@/components/layout/AppFrame';
import { basePath } from '@/lib/basePath';
import { queryClient as defaultQueryClient } from '@/lib/queryClient';
import { HOME } from '@/lib/returnTo';
import AuthCallback from '@/pages/AuthCallback';
import NotFound from '@/pages/NotFound';
import Projects from '@/pages/Projects';
import SignIn from '@/pages/SignIn';
import { ProjectListStateProvider } from '@/state/projectListState';

/** The routes. Every page but the sign-in screen and its callback needs a caller. */
export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<SignIn />} />
      <Route path="/auth/callback" element={<AuthCallback />} />
      <Route element={<RequireCaller />}>
        <Route element={<AppFrame />}>
          <Route index element={<Navigate to={HOME} replace />} />
          <Route path="/projects" element={<Projects />} />
          <Route path="*" element={<NotFound />} />
        </Route>
      </Route>
    </Routes>
  );
}

export default function App({
  queryClient = defaultQueryClient,
}: {
  queryClient?: QueryClient;
}) {
  // The page's toasts: one manager per app, so a test's app starts with none.
  const [toasts] = useState(() => createToastManager());
  return (
    <ErrorBoundary>
      <QueryClientProvider client={queryClient}>
        <BrowserRouter basename={basePath() || '/'}>
          <AuthProvider>
            <Toaster toastManager={toasts}>
              <ProjectListStateProvider>
                <AppRoutes />
              </ProjectListStateProvider>
            </Toaster>
          </AuthProvider>
        </BrowserRouter>
      </QueryClientProvider>
    </ErrorBoundary>
  );
}
