import { createContext, useContext } from 'react';
import type { AuthConfig } from '@/api/auth';
import type { Session } from './session';

export interface AuthContextValue {
  /** How the server authenticates (GET /auth/config). */
  config: AuthConfig;
  /** The session, or null when nobody is signed in. */
  session: Session | null;
  /**
   * Whether a page without a caller may send the user to the identity
   * provider on its own. False once the user signed out or was signed out,
   * until they sign in from the sign-in screen.
   */
  mayRedirect: () => boolean;
  /**
   * Where the page at here goes when its caller was just signed out on it:
   * the sign-in screen, saying why. Null otherwise: then the plain sign-in
   * screen, coming back to the page.
   */
  exitTo: (here: string) => string | null;
  /** Signs in on a dummy server with a token the page makes. */
  signInWithDummy: (username: string, groups: string[]) => void;
  /** Leaves for the identity provider's sign-in page (oidc). */
  startSignIn: (returnTo: string) => Promise<void>;
  /** Finishes the sign-in the provider sent back; returns where to go. */
  completeSignIn: (url: string) => Promise<string>;
  /** Forgets the tokens, and ends the session at the provider if it can. */
  signOut: () => Promise<void>;
}

export const AuthContext = createContext<AuthContextValue | null>(null);

export function useAuth(): AuthContextValue {
  const value = useContext(AuthContext);
  if (!value) throw new Error('useAuth must be used within an AuthProvider');
  return value;
}
