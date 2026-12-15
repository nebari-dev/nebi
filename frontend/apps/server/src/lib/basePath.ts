// nebi-server injects server.base_path into the page as
// window.__NEBI_BASE_PATH__ when there is one, so the app works behind a
// prefix: the router's basename, the API's URL and the URLs the identity
// provider redirects to all start with it.
declare global {
  interface Window {
    __NEBI_BASE_PATH__?: string;
  }
}

/** The base path: "" for none, or "/x" with no trailing "/". */
export function basePath(): string {
  return window.__NEBI_BASE_PATH__ ?? '';
}

/** The URL of the API's routes, under the base path, on the page's origin. */
export function apiBaseUrl(): string {
  return `${basePath()}/api/v1`;
}

/** The absolute URL of a path of the app, such as "/auth/callback". */
export function appUrl(path: string): string {
  return `${window.location.origin}${basePath()}${path}`;
}
