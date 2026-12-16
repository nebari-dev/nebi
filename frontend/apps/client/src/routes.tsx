// The app's routes. Each page is loaded when first visited, from its own
// directory under src/pages, which exports Component. The frame stays on
// screen while a page's code loads (it shows the shared loading state in
// place of the page), and a page whose code fails to load shows the failed
// page inside the frame.
import { type ComponentType, lazy } from 'react';
import { Navigate, type RouteObject } from 'react-router-dom';
import { PageFailed } from '@/components/ErrorBoundary';
import { AppFrame } from '@/components/layout/AppFrame';

/** A page loaded when first rendered; its module exports Component. */
function page(load: () => Promise<{ Component: ComponentType }>) {
  return lazy(async () => ({ default: (await load()).Component }));
}

export const routes: RouteObject[] = [
  {
    element: <AppFrame />,
    errorElement: (
      <AppFrame>
        <PageFailed />
      </AppFrame>
    ),
    children: [
      { index: true, element: <Navigate to="/projects" replace /> },
      {
        path: 'projects',
        Component: page(() => import('@/pages/projects-list')),
      },
      {
        path: 'projects/new',
        Component: page(() => import('@/pages/project-create')),
      },
      {
        path: 'projects/:id',
        Component: page(() => import('@/pages/project-detail')),
      },
      {
        path: 'projects/:id/versions/new',
        Component: page(() => import('@/pages/version-new')),
      },
      {
        path: 'projects/:id/versions/:version',
        Component: page(() => import('@/pages/version-detail')),
      },
      {
        path: 'projects/:id/compare',
        Component: page(() => import('@/pages/compare')),
      },
      { path: 'jobs', Component: page(() => import('@/pages/jobs/JobsList')) },
      {
        path: 'jobs/:id',
        Component: page(() => import('@/pages/jobs/JobDetail')),
      },
      {
        path: 'registries',
        Component: page(() => import('@/pages/registries')),
      },
      { path: 'server', Component: page(() => import('@/pages/server')) },
      { path: '*', Component: page(() => import('@/pages/not-found')) },
    ],
  },
];
