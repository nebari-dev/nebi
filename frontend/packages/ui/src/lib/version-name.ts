/**
 * What names a version in running text (assumption 31 of
 * https://github.com/nebari-dev/nebi/issues/740, answer 8 of
 * https://github.com/nebari-dev/nebi/issues/739): its description in
 * typographic quotes, then the first 7 characters of its ID in brackets,
 * as in “Added seaborn” (4a2e9f1). A version known only by its ID, or
 * pulled without a description, is named by the brackets alone: (4a2e9f1).
 * A version has no number.
 */
export interface NamedVersion {
  /** The version's description. */
  description?: string | null;
  /** The version's ID, a hash: only its first 7 characters are shown. */
  id: string;
}

/** How many characters of a version's ID name it. */
export const SHORT_ID_LENGTH = 7;

/**
 * The short form of a version's ID: its first 7 characters. On a version's
 * own row and in the details header it stands apart from the description,
 * in code font.
 */
export function shortId(id: string): string {
  return id.slice(0, SHORT_ID_LENGTH);
}

/**
 * The name of a version known only by its ID, in running text: its short
 * ID in brackets, as versionName() ends: (4a2e9f1).
 */
export function versionIdName(id: string): string {
  return `(${shortId(id)})`;
}

/**
 * The plain characters that name a version, for a tooltip, an accessible
 * name or a toast: “Added seaborn” (4a2e9f1); (4a2e9f1) when it has no
 * description. No screen builds the string itself.
 */
export function versionName(version: NamedVersion): string {
  const description = (version.description ?? '').trim();
  return description
    ? `“${description}” ${versionIdName(version.id)}`
    : versionIdName(version.id);
}
