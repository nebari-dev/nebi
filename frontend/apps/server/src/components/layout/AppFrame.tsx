import { AccountMenu } from '@nebi/ui/components/account-menu';
import { Button } from '@nebi/ui/components/ui/button';
import { Outlet, useLocation } from 'react-router-dom';
import { useAuth } from '@/auth/context';
import { useCurrentUser } from '@/auth/useCurrentUser';
import { ErrorBoundary } from '@/components/ErrorBoundary';
import { AppHeader } from './AppHeader';

/** The frame of every page that has a caller: the top bar and the page. */
export function AppFrame() {
  const { signOut } = useAuth();
  const me = useCurrentUser();
  // A new page starts without the error of the last one.
  const { pathname } = useLocation();
  return (
    <div className="flex min-h-screen flex-col bg-canvas">
      <AppHeader
        account={
          me.data ? (
            <AccountMenu
              username={me.data.username}
              email={me.data.email || undefined}
              note={me.data.admin ? 'Server admin' : undefined}
              onSignOut={() => void signOut()}
            />
          ) : me.isError ? (
            <Button variant="ghost" onClick={() => void signOut()}>
              Sign out
            </Button>
          ) : null
        }
      />
      <ErrorBoundary key={pathname}>
        <Outlet />
      </ErrorBoundary>
    </div>
  );
}
