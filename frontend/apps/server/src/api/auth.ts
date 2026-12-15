import { request } from './http';
import type { components } from './schema.gen';

export type AuthConfig = components['schemas']['AuthConfig'];
export type CurrentUser = components['schemas']['CurrentUser'];

export const authApi = {
  /** How the server authenticates. Needs no token. */
  config: (signal?: AbortSignal) =>
    request<AuthConfig>('/auth/config', { authenticated: false, signal }),
  /** Who the caller is, admin included. */
  me: (signal?: AbortSignal) => request<CurrentUser>('/auth/me', { signal }),
};
