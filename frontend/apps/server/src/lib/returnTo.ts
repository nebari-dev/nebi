/** Where the app goes when there is no page to go back to. */
export const HOME = '/projects';

/**
 * The page to go back to after signing in, or null. Only a path of this
 * app is taken, so a crafted link cannot send the user to another origin,
 * and never the sign-in pages themselves.
 */
export function safeReturnTo(value: unknown): string | null {
  if (typeof value !== 'string') return null;
  if (!value.startsWith('/') || value.startsWith('//')) return null;
  if (value.startsWith('/\\') || value.includes('\\')) return null;
  if (/^\/(login|auth\/callback)(\/|\?|#|$)/.test(value)) return null;
  return value;
}

/** The sign-in screen's URL, coming back to returnTo, saying why. */
export function signInPath(
  returnTo: string,
  reason?: 'expired' | 'failed' | 'unavailable',
): string {
  const params = new URLSearchParams();
  const back = safeReturnTo(returnTo);
  if (back && back !== HOME) params.set('returnTo', back);
  if (reason) params.set('reason', reason);
  const query = params.toString();
  return query ? `/login?${query}` : '/login';
}
