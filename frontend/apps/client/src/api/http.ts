import { apiBaseUrl } from '@/lib/basePath';
import { ApiError } from './errors';
import type { ApiPath } from './types';

// How the page reaches the client API. The browser sends nebi-web's
// HttpOnly session cookie with every same-origin request, and the desktop
// window needs no credential: the page never reads, stores or sends a
// token (assumption 14 of https://github.com/nebari-dev/nebi/issues/740).
// No component calls fetch: each resource has its module in src/api, built
// on request() below.

type QueryValue = string | number | boolean | undefined | null;

/** Query parameters: a list repeats the parameter. */
export type Query = Record<string, QueryValue | readonly QueryValue[]>;

let sessionEnded: () => void = () => {};

/**
 * Sets what happens when the API answers 401: the session is over, because
 * nebi-web restarted and the cookie no longer matches (assumption 23). The
 * app shows the session-over page; nothing retries.
 */
export function onSessionEnded(handler: () => void): void {
  sessionEnded = handler;
}

/**
 * A path of the API with its parameters put in, each encoded:
 * apiPath('/projects/{id}', { id }) is "/projects/1f0e…".
 */
export function apiPath<P extends ApiPath>(
  template: P,
  params: Record<string, string | number> = {},
): string {
  return template.replace(/\{([^}]+)\}/g, (_, name: string) => {
    const value = params[name];
    if (value === undefined)
      throw new Error(`apiPath: no ${name} for ${template}`);
    return encodeURIComponent(String(value));
  });
}

/** The absolute URL of an API path with a query, under the base path. */
export function apiUrl(path: string, query?: Query): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query ?? {})) {
    const values = Array.isArray(value) ? value : [value];
    for (const v of values) {
      if (v !== undefined && v !== null) params.append(key, String(v));
    }
  }
  const search = params.toString();
  return `${window.location.origin}${apiBaseUrl()}${path}${search ? `?${search}` : ''}`;
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  query?: Query;
  body?: unknown;
  signal?: AbortSignal;
}

async function send(
  path: string,
  options: RequestOptions,
  accept: string,
): Promise<Response> {
  const { method = 'GET', query, body, signal } = options;
  const headers: Record<string, string> = { Accept: accept };
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  let response: Response;
  try {
    response = await fetch(apiUrl(path, query), {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal,
      credentials: 'same-origin',
      cache: 'no-store',
    });
  } catch (error) {
    if (signal?.aborted) throw error;
    throw new ApiError(0, 'network_error', 'Nebi could not be reached.');
  }
  if (response.status === 401) {
    sessionEnded();
  }
  if (!response.ok) throw await ApiError.fromResponse(response);
  return response;
}

/**
 * Calls the client API at path (under /api/v1) and returns the JSON body,
 * or undefined for a 204. Every refusal is thrown as an ApiError; a 401
 * also ends the session (onSessionEnded).
 */
export async function request<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const response = await send(path, options, 'application/json');
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

/** As request(), for a route that answers plain text, such as a log. */
export async function requestText(
  path: string,
  options: RequestOptions = {},
): Promise<string> {
  const response = await send(path, options, 'text/plain');
  return response.text();
}

/**
 * As request(), for a route that answers 200 with a body or 204 with none,
 * such as POST /desktop/pick-folder when the user cancels: null for 204.
 */
export async function requestOrNoContent<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T | null> {
  const response = await send(path, options, 'application/json');
  if (response.status === 204) return null;
  return (await response.json()) as T;
}
