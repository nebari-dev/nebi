import { createContext, useContext } from 'react';
import { type DataRouter, useLocation } from 'react-router-dom';

/** The app's router, for useCurrentPathname. */
export const AppRouterContext = createContext<DataRouter | null>(null);

/**
 * Returns a function that reads the path the app is at, without the base
 * path. useLocation answers for the page on screen, which stays until the
 * code of the next one is there (see AppFrame). What runs outside a page,
 * such as the end of a job, has to go by where the user went.
 */
export function useCurrentPathname(): () => string {
  const router = useContext(AppRouterContext);
  const { pathname } = useLocation();
  return () => {
    if (!router) return pathname;
    const current = router.state.location.pathname;
    const base = (router.basename ?? '/').replace(/\/+$/, '');
    return base && current.startsWith(base)
      ? current.slice(base.length) || '/'
      : current;
  };
}
