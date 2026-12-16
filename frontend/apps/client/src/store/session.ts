import { create } from 'zustand';

/**
 * Whether this page's session with nebi-web is over: the API answered 401
 * because nebi-web restarted and the cookie no longer matches its new
 * token (assumption 23 of https://github.com/nebari-dev/nebi/issues/740).
 * Once over, the app shows only the session-over page; nothing retries.
 */
interface SessionState {
  over: boolean;
  end: () => void;
}

export const useSession = create<SessionState>((set) => ({
  over: false,
  end: () => set({ over: true }),
}));
