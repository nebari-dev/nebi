// The app's routes. Each page is loaded when first visited, from its own
// directory under src/pages, which exports Component. The page on screen
// stays while the next one's code loads (see AppFrame), and main.tsx loads
// the code of every page once the browser is idle, so that wait is near
// zero. A page whose code fails to load shows the failed page inside the
// frame.
import { type ComponentType, lazy, useState } from 'react';
import { matchRoutes, Navigate, type RouteObject } from 'react-router-dom';
import { PageFailed } from '@/components/ErrorBoundary';
import { AppFrame } from '@/components/layout/AppFrame';

type LoadPage = () => Promise<{ Component: ComponentType }>;

/** The pages that page() made, with what loads the code of each. */
const loads = new Map<unknown, () => Promise<unknown>>();

/**
 * A page loaded when first rendered; its module exports Component. Once its
 * code is there it renders at once: a lazy component would wait once more,
 * and React keeps the fallback of such a wait on screen for 300 ms.
 */
function page(load: LoadPage): ComponentType {
  let loaded: ComponentType | undefined;
  const loadOnce = async () => {
    loaded ??= (await load()).Component;
    return { default: loaded };
  };
  const Lazy = lazy(loadOnce);
  function Page() {
    // Kept for as long as the page is mounted, so it never mounts again.
    const [Content] = useState<ComponentType>(() => loaded ?? Lazy);
    return <Content />;
  }
  loads.set(Page, loadOnce);
  return Page;
}

/**
 * Loads the code of every page. Best effort: one that fails is loaded
 * again when it is visited.
 */
export function preloadPages() {
  for (const load of loads.values()) load().catch(() => {});
}

/**
 * Loads the code of the page a URL path shows; the bare address shows the
 * projects. Best effort, as above.
 */
export async function preloadPage(
  pathname: string,
  basename?: string,
): Promise<void> {
  const matches = matchRoutes(routes, pathname, basename) ?? [];
  if (matches.some(({ route }) => route.index)) {
    return preloadPage('/projects');
  }
  await Promise.all(
    matches.map(({ route }) =>
      loads
        .get(route.Component)?.()
        .catch(() => {}),
    ),
  );
}

// A project and one of its versions are the same page, so they share one
// component: choosing another version keeps the page and its focus.
const ProjectPage = page(() => import('@/pages/project-detail'));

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
        Component: ProjectPage,
      },
      {
        path: 'projects/:id/versions/new',
        Component: page(() => import('@/pages/version-new')),
      },
      {
        path: 'projects/:id/versions/:version',
        Component: ProjectPage,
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
