import { act, render, screen } from '@testing-library/react';
import { lazy, Suspense } from 'react';
import { createMemoryRouter, Outlet, RouterProvider } from 'react-router-dom';
import { expect, it } from 'vitest';
import { AppRouterContext, useCurrentPathname } from './useCurrentPathname';

it.each([undefined, '/nebi'])(
  'answers for the next page while its code loads (base path %s)',
  async (basename) => {
    let current = () => '';
    const Frame = () => {
      current = useCurrentPathname();
      return (
        <Suspense fallback="loading">
          <Outlet />
        </Suspense>
      );
    };
    const Never = lazy(() => new Promise<never>(() => {}));
    const router = createMemoryRouter(
      [
        {
          element: <Frame />,
          children: [
            { path: 'form', element: <p>the form</p> },
            { path: 'project', element: <Never /> },
          ],
        },
      ],
      { basename, initialEntries: [`${basename ?? ''}/form`] },
    );
    render(
      <AppRouterContext value={router}>
        <RouterProvider router={router} />
      </AppRouterContext>,
    );
    expect(current()).toBe('/form');
    await act(() => router.navigate('/project'));
    expect(screen.getByText('the form')).toBeInTheDocument();
    expect(current()).toBe('/project');
  },
);
