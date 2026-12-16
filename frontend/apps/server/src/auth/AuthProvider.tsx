import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  type ReactNode,
  useCallback,
  useMemo,
  useRef,
  useSyncExternalStore,
} from 'react';
import { useNavigate } from 'react-router-dom';
import { authApi } from '@/api/auth';
import { setCredentials } from '@/api/http';
import { FullPageMessage } from '@/components/FullPageMessage';
import { basePath } from '@/lib/basePath';
import { HOME, safeReturnTo, signInPath } from '@/lib/returnTo';
import { browser } from './browser';
import { AuthContext, type AuthContextValue } from './context';
import { makeDummyToken } from './dummy';
import { OidcSignIn } from './oidc';
import {
  getSession,
  type Session,
  setSession,
  subscribeSession,
} from './session';

/** An access token this close to its expiry is renewed before it is sent. */
const RENEW_BEFORE_SECONDS = 30;

/** The page's path under the base path, with its query and fragment. */
function currentPath(): string {
  const { pathname, search, hash } = window.location;
  const base = basePath();
  const path =
    base && pathname.startsWith(base) ? pathname.slice(base.length) : pathname;
  return (path || '/') + search + hash;
}

/**
 * Loads how the server authenticates and holds the signed-in session: the
 * tokens in memory, the credentials of every API request, and what a 401
 * does (https://github.com/nebari-dev/nebi/issues/742, assumptions 30 and
 * 41).
 */
export function AuthProvider({ children }: { children: ReactNode }) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const session = useSyncExternalStore(subscribeSession, getSession);
  const config = useQuery({
    queryKey: ['auth', 'config'],
    queryFn: ({ signal }) => authApi.config(signal),
    staleTime: Number.POSITIVE_INFINITY,
  });
  const oidc = useMemo(
    () => (config.data?.type === 'oidc' ? new OidcSignIn(config.data) : null),
    [config.data],
  );
  // False after a sign-out or a refused token, so the pages that need a
  // caller do not send the user straight back to the provider.
  const redirectAllowed = useRef(true);
  const completions = useRef(new Map<string, Promise<string>>());

  // Where RequireCaller sends the page that was open when its caller was
  // signed out.
  const exit = useRef<{ from: string; to: string } | null>(null);

  // Signs the user out of the page. The page they are on, now without a
  // caller, sends them on to `to`: RequireCaller does the navigation, in
  // the same render that sees the session gone.
  const leave = useCallback(
    (to: string) => {
      redirectAllowed.current = false;
      exit.current = { from: currentPath(), to };
      setSession(null);
      // Everything read as the caller goes; the sign-in settings stay.
      queryClient.removeQueries({
        predicate: ({ queryKey }) =>
          !(queryKey[0] === 'auth' && queryKey[1] === 'config'),
      });
    },
    [queryClient],
  );

  // A new session: pages without a caller go to the plain sign-in screen
  // again, and may send the user to the provider.
  const enter = useCallback((next: Session) => {
    redirectAllowed.current = true;
    exit.current = null;
    setSession(next);
  }, []);

  // Every API request reads its credentials here. Set during render, so
  // they are in place before any child's query runs.
  setCredentials({
    token: async () => {
      const current = getSession();
      if (!current) return null;
      if (
        oidc &&
        current.expiresAt !== undefined &&
        current.expiresAt - Date.now() / 1000 < RENEW_BEFORE_SECONDS
      ) {
        const renewed = await oidc.renew(current);
        if (renewed && getSession() === current) setSession(renewed);
        return renewed?.accessToken ?? current.accessToken;
      }
      return current.accessToken;
    },
    renew: async () => {
      const current = getSession();
      if (!current || !oidc) return null;
      const renewed = await oidc.renew(current);
      if (!renewed) return null;
      if (getSession() === current) setSession(renewed);
      return renewed.accessToken;
    },
    unauthorized: () => {
      if (getSession()) leave(signInPath(currentPath(), 'expired'));
    },
  });

  const value = useMemo<AuthContextValue | null>(() => {
    if (!config.data) return null;
    return {
      config: config.data,
      session,
      mayRedirect: () => redirectAllowed.current,
      exitTo: (here) => (exit.current?.from === here ? exit.current.to : null),
      signInWithDummy: (username, groups) => {
        enter({ kind: 'dummy', accessToken: makeDummyToken(username, groups) });
      },
      startSignIn: async (returnTo) => {
        if (!oidc) return;
        redirectAllowed.current = true;
        try {
          browser.assign(await oidc.signInUrl(safeReturnTo(returnTo) ?? HOME));
        } catch {
          // The sign-in screen, or a page that was about to leave for the
          // provider: either way, to the sign-in screen saying why.
          redirectAllowed.current = false;
          navigate(signInPath(returnTo, 'unavailable'), { replace: true });
        }
      },
      completeSignIn: (url) => {
        if (!oidc) return Promise.reject(new Error('not an oidc server'));
        // React runs a mount effect twice in development; the code can be
        // swapped for tokens once.
        let completion = completions.current.get(url);
        if (!completion) {
          completion = oidc.complete(url).then(({ session, returnTo }) => {
            enter(session);
            return safeReturnTo(returnTo) ?? HOME;
          });
          completions.current.set(url, completion);
        }
        return completion;
      },
      signOut: async () => {
        const current = getSession();
        const endSession = oidc ? await oidc.endSessionUrl(current) : null;
        leave('/login');
        if (endSession) browser.assign(endSession);
      },
    };
  }, [config.data, session, oidc, leave, enter, navigate]);

  if (config.isPending) {
    return <FullPageMessage busy title="Loading…" />;
  }
  if (!value) {
    return (
      <FullPageMessage
        title="Couldn’t reach the server"
        description="The server’s sign-in settings could not be loaded. Check your network, then try again."
        action={{ label: 'Try again', onClick: () => void config.refetch() }}
      />
    );
  }
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}
