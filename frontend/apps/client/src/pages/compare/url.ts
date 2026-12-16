// The compare screen's URL, /projects/:id/compare, and what its search
// parameters carry, so that every way into it (the version toolbar, the
// sync dialogs' "Compare newest versions") builds the same link:
//
//   from      the version Compare was opened from: the base when the URL
//             names none, and where "Exit Compare" goes back to
//   base, to  the two versions compared, each a full ID (a tag or a prefix
//             of at least 4 characters works too, as the API takes)
//   platform  the platform of the resolved packages shown
//   back      where "Exit Compare" goes instead, a path of the same
//             project's pages (a dialog that opened compare, say)
//
// The prototype carries the same parameters (from, base, to, back).

export interface CompareLink {
  from?: string;
  base?: string;
  to?: string;
  platform?: string;
  back?: string;
}

/** The URL of the compare screen of a project. */
export function compareUrl(projectId: string, link: CompareLink = {}): string {
  const params = new URLSearchParams();
  for (const key of ['from', 'base', 'to', 'platform', 'back'] as const) {
    const value = link[key];
    if (value) params.set(key, value);
  }
  const query = params.toString();
  return `/projects/${projectId}/compare${query ? `?${query}` : ''}`;
}

/**
 * Where "Exit Compare" goes: back when it is a page of the same project,
 * else the version Compare was opened from, else the project.
 */
export function exitUrl(projectId: string, params: URLSearchParams): string {
  const project = `/projects/${projectId}`;
  const back = params.get('back');
  if (
    back &&
    (back === project ||
      back.startsWith(`${project}/`) ||
      back.startsWith(`${project}?`))
  ) {
    return back;
  }
  const from = params.get('from');
  return from ? `${project}/versions/${encodeURIComponent(from)}` : project;
}
