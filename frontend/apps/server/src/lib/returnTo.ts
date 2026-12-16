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
  // A browser drops a tab or a newline from a URL, so '/\t/evil.example'
  // is read as '//evil.example', another origin.
  // biome-ignore lint/suspicious/noControlCharactersInRegex: control characters are what it refuses.
  if (/[\u0000-\u001f\u007f]/.test(value)) return null;
  if (!sameOrigin(value)) return null;
  if (/^\/(login|auth\/callback)(\/|\?|#|$)/.test(value)) return null;
  return value;
}

/** Whether path, read as a browser reads it, stays on this page's origin. */
function sameOrigin(path: string): boolean {
  const { origin } = window.location;
  try {
    return new URL(path, origin).origin === origin;
  } catch {
    return false;
  }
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
