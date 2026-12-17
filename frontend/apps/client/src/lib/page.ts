import { matchPath } from 'react-router-dom';

/**
 * The page a path shows. Each path is a page of its own, except that a
 * project and its versions are one: the project page with another version
 * selected.
 */
export function pageOf(pathname: string): string {
  const version = matchPath('/projects/:id/versions/:version', pathname);
  if (version && version.params.version !== 'new') {
    return `/projects/${version.params.id}`;
  }
  return pathname;
}
