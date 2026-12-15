// nebi-web started with --base-path injects it into the page as
// window.__NEBI_BASE_PATH__, so the app works behind a prefix: the
// router's basename, the API's URLs and the URLs of downloads all start
// with it (https://github.com/nebari-dev/nebi/issues/746). The desktop
// window and a nebi-web without a base path have none.
declare global {
  interface Window {
    __NEBI_BASE_PATH__?: string;
  }
}

/** The base path: "" for none, or "/x" with no trailing "/". */
export function basePath(): string {
  return (window.__NEBI_BASE_PATH__ ?? '').replace(/\/+$/, '');
}

/** The URL of the client API's routes, under the base path, on the page's origin. */
export function apiBaseUrl(): string {
  return `${basePath()}/api/v1`;
}
