// A dummy server (auth.type dummy, https://github.com/nebari-dev/nebi/issues/744)
// believes any JWT with a user claim. The page makes that token itself from
// the username and groups typed on the sign-in screen: three base64url parts,
// of which the third, the signature, is empty (assumption 6 of 744), as
// DummyToken in internal/server/api makes it.

/** The longest username the server takes, in bytes (core.MaxSubjectBytes). */
export const MAX_USERNAME_BYTES = 255;

function base64url(text: string): string {
  const bytes = new TextEncoder().encode(text);
  let binary = '';
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary)
    .replace(/\+/g, '-')
    .replace(/\//g, '_')
    .replace(/=+$/, '');
}

/** The unsigned token of a user who is in groups. */
export function makeDummyToken(username: string, groups: string[]): string {
  const header = base64url(JSON.stringify({ alg: 'none', typ: 'JWT' }));
  const claims =
    groups.length > 0 ? { user: username, groups } : { user: username };
  return `${header}.${base64url(JSON.stringify(claims))}.`;
}

/** The group names in a comma-separated list, trimmed, each once. */
export function parseGroups(text: string): string[] {
  const groups = text
    .split(',')
    .map((group) => group.trim())
    .filter(Boolean);
  return [...new Set(groups)];
}

/** Why a username cannot be used, or null when it can. */
export function usernameProblem(username: string): string | null {
  const trimmed = username.trim();
  if (!trimmed) return 'Enter a username.';
  if (new TextEncoder().encode(trimmed).length > MAX_USERNAME_BYTES) {
    return 'This username is too long.';
  }
  return null;
}
