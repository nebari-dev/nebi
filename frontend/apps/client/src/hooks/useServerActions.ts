// Whether an action that needs the server can run now, and why not, read
// from GET /server (a local read: a stored connection is not a reachable
// one). A screen disables its server buttons with available and shows
// reason in their tooltip; there is no banner in the frame.
//
//   const server = useServerActions();
//   <Button disabled={!server.available} title={server.reason}>Push</Button>
import { useServerStatus } from './useServer';

export type ServerUnavailable =
  | 'loading'
  | 'not_connected'
  | 'auth_expired'
  | 'unreachable';

export interface ServerActions {
  available: boolean;
  /** Why not, as a code a screen can branch on. */
  why?: ServerUnavailable;
  /** Why not, in the user's words. */
  reason?: string;
  /** The server's URL, when connected. */
  url?: string;
}

export const SERVER_UNAVAILABLE_TEXT: Record<ServerUnavailable, string> = {
  loading: 'Checking the server connection…',
  not_connected: 'Connect to a server first.',
  auth_expired: 'Your sign-in to the server has expired. Sign in again.',
  unreachable:
    'The server isn’t answering. Check your network, then try again.',
};

export function useServerActions(): ServerActions {
  const { data } = useServerStatus();
  const connection = data?.connection;
  const url = connection?.url;
  const unavailable = (why: ServerUnavailable): ServerActions => ({
    available: false,
    why,
    reason: SERVER_UNAVAILABLE_TEXT[why],
    url,
  });
  if (!data) return unavailable('loading');
  if (!connection) return unavailable('not_connected');
  if (connection.auth_expired) return unavailable('auth_expired');
  if (connection.unreachable_since) return unavailable('unreachable');
  return { available: true, url };
}
