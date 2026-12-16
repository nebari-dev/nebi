import { apiBaseUrl } from '@/lib/basePath';
import { ApiError } from './errors';

/**
 * How requests get their credentials. The auth layer (src/auth) sets them:
 * the API modules know nothing of tokens, and no component calls fetch.
 */
export interface Credentials {
  /** The access token to send, renewing it first when it is about to expire. */
  token: () => Promise<string | null>;
  /** A new access token after a 401, or null when there is none to get. */
  renew: () => Promise<string | null>;
  /** The API refused the token and no new one could be had: sign in again. */
  unauthorized: () => void;
}

let credentials: Credentials = {
  token: async () => null,
  renew: async () => null,
  unauthorized: () => {},
};

export function setCredentials(next: Credentials): void {
  credentials = next;
}

type QueryValue = string | number | boolean | undefined;

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  query?: Record<string, QueryValue>;
  body?: unknown;
  signal?: AbortSignal;
  /** False for the routes that need no token, such as GET /auth/config. */
  authenticated?: boolean;
}

function url(path: string, query?: Record<string, QueryValue>): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(query ?? {})) {
    if (value !== undefined) params.set(key, String(value));
  }
  const search = params.toString();
  return `${apiBaseUrl()}${path}${search ? `?${search}` : ''}`;
}

/**
 * Calls the API at path (under /api/v1) and returns the JSON body. A 401
 * renews the access token once and sends the request again; if that is
 * refused too, the user is sent to sign in. Every refusal is thrown as an
 * ApiError. No cookie is sent or kept: the token is the only credential.
 */
export async function request<T>(
  path: string,
  options: RequestOptions = {},
): Promise<T> {
  const { method = 'GET', query, body, signal } = options;
  const authenticated = options.authenticated ?? true;
  const send = async (token: string | null): Promise<Response> => {
    const headers: Record<string, string> = { Accept: 'application/json' };
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    if (token) headers.Authorization = `Bearer ${token}`;
    try {
      return await fetch(url(path, query), {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        signal,
        credentials: 'omit',
        cache: 'no-store',
      });
    } catch (error) {
      if (signal?.aborted) throw error;
      throw new ApiError(
        0,
        'network_error',
        'The server could not be reached.',
      );
    }
  };

  let response = await send(authenticated ? await credentials.token() : null);
  if (response.status === 401 && authenticated) {
    const renewed = await credentials.renew();
    if (renewed) response = await send(renewed);
    if (response.status === 401) credentials.unauthorized();
  }
  if (!response.ok) throw await ApiError.fromResponse(response);
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}
