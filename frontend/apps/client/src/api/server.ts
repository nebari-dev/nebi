// The connection to the team server: its state, probing, connecting with a
// token or a dummy user name, browser sign-ins, verifying and
// disconnecting. The token passed to connect() is the only credential the
// page ever handles, and only on its way to the client API.
import { apiPath, request } from './http';
import type { BodyOf, ResponseOf } from './types';

export type ServerStatusResponse = ResponseOf<'/server', 'get', 200>;
export type ConnectServerRequest = BodyOf<'/server/connect', 'post'>;
export type ServerConnectionResponse = ResponseOf<
  '/server/connect',
  'post',
  200
>;
export type ServerInfo = ResponseOf<'/server/probe', 'post', 200>;
export type SignIn = ResponseOf<'/server/sign-ins', 'post', 201>;
export type SignInStatus = ResponseOf<'/server/sign-ins/{id}', 'get', 200>;

export const serverApi = {
  /** GET /server: the connection, if any, and the linked projects' count. */
  status: (signal?: AbortSignal) =>
    request<ServerStatusResponse>('/server', { signal }),

  /** DELETE /server: disconnects, forgetting the stored credentials. */
  disconnect: () => request<void>('/server', { method: 'DELETE' }),

  /** POST /server/probe: how a server at url authenticates. */
  probe: (url: string) =>
    request<ServerInfo>('/server/probe', { method: 'POST', body: { url } }),

  /** POST /server/connect: connects with a token or a dummy user name. */
  connect: (body: ConnectServerRequest) =>
    request<ServerConnectionResponse>('/server/connect', {
      method: 'POST',
      body,
    }),

  /** POST /server/verify: checks the stored connection against the server. */
  verify: () =>
    request<ServerConnectionResponse>('/server/verify', { method: 'POST' }),

  /** POST /server/sign-ins: starts a browser sign-in to the server at url. */
  startSignIn: (url: string) =>
    request<SignIn>('/server/sign-ins', { method: 'POST', body: { url } }),

  /**
   * GET /server/sign-ins/{id}: the sign-in's state; with wait the call
   * holds until it changes or a timeout.
   */
  signIn: (id: string, wait = false, signal?: AbortSignal) =>
    request<SignInStatus>(apiPath('/server/sign-ins/{id}', { id }), {
      query: wait ? { wait: true } : undefined,
      signal,
    }),

  /** DELETE /server/sign-ins/{id}: cancels a sign-in. */
  cancelSignIn: (id: string) =>
    request<void>(apiPath('/server/sign-ins/{id}', { id }), {
      method: 'DELETE',
    }),
};
