// The signed-in session, kept in this module's memory and nowhere else
// (https://github.com/nebari-dev/nebi/issues/742, assumption 41): no token
// is ever written to localStorage, sessionStorage or a cookie. It is gone
// when the tab closes or reloads; a reload signs in again, at the identity
// provider, which answers at once while its own session is alive.

export interface Session {
  /** How the token was got: made by the page, or from the identity provider. */
  kind: 'dummy' | 'oidc';
  accessToken: string;
  /** Renews the access token while the tab is open (oidc only). */
  refreshToken?: string;
  /** Names the session at the provider when signing out (oidc only). */
  idToken?: string;
  /** When the access token expires, in seconds since the epoch, if known. */
  expiresAt?: number;
}

let current: Session | null = null;
const listeners = new Set<() => void>();

export function getSession(): Session | null {
  return current;
}

export function setSession(session: Session | null): void {
  current = session;
  for (const listener of listeners) listener();
}

export function subscribeSession(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}
