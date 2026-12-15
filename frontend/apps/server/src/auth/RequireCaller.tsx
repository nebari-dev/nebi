import { useEffect } from 'react';
import { Navigate, Outlet, useLocation } from 'react-router-dom';
import { FullPageMessage } from '@/components/FullPageMessage';
import { signInPath } from '@/lib/returnTo';
import { useAuth } from './context';

/**
 * Opens the routes inside it only for a signed-in caller
 * (https://github.com/nebari-dev/nebi/issues/742, assumption 30). Anyone
 * else goes to sign in and comes back to this page: straight to the
 * identity provider on an oidc server, unless they just signed out, and to
 * the sign-in screen otherwise.
 */
export function RequireCaller() {
  const { config, session, mayRedirect, exitTo, startSignIn } = useAuth();
  const location = useLocation();
  const here = `${location.pathname}${location.search}${location.hash}`;
  const toProvider = !session && config.type === 'oidc' && mayRedirect();

  useEffect(() => {
    if (toProvider) void startSignIn(here);
  }, [toProvider, startSignIn, here]);

  if (session) return <Outlet />;
  if (toProvider) return <FullPageMessage busy title="Signing in…" />;
  return <Navigate to={exitTo(here) ?? signInPath(here)} replace />;
}
