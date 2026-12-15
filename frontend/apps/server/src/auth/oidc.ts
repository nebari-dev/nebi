import {
  OidcClient,
  type RefreshState,
  type SigninResponse,
  WebStorageStateStore,
} from 'oidc-client-ts';
import type { AuthConfig } from '@/api/auth';
import { appUrl } from '@/lib/basePath';
import type { Session } from './session';

// The page signs in at the identity provider itself, with the authorization
// code flow and PKCE, as a public client with the client ID GET /auth/config
// hands out (https://github.com/nebari-dev/nebi/issues/742, assumption 41).
// It uses OidcClient of oidc-client-ts, the protocol layer without the
// UserManager: the UserManager keeps the user, tokens included, in web
// storage, while here the tokens go to src/auth/session.ts, in memory.
//
// What may touch sessionStorage: the state of a sign-in in progress, under
// "nebi.oidc.<state>", which OidcClient writes in createSigninRequest and
// must read back after the redirect to the provider. It holds the PKCE code
// verifier, the state, the nonce, the client ID, the redirect URI, the
// scopes and the page to go back to; never a token. It is removed when the
// sign-in comes back, with any other sign-in left in progress
// (clearPendingSignIns). Nothing else of this app is kept in sessionStorage.

/** The prefix of the keys of sign-ins in progress in sessionStorage. */
export const PENDING_SIGNIN_PREFIX = 'nebi.oidc.';

/** The path the identity provider redirects to after a sign-in. */
export const CALLBACK_PATH = '/auth/callback';
/** The path it redirects to after a sign-out: the sign-in screen. */
export const SIGNED_OUT_PATH = '/login';

/** The state the page round-trips through the provider. */
interface SignInState {
  returnTo: string;
}

export class OidcSignIn {
  private readonly client: OidcClient;
  private renewal: Promise<Session | null> | null = null;

  constructor(config: AuthConfig) {
    if (!config.issuer_url || !config.client_id) {
      throw new Error('the server gave no identity provider to sign in at');
    }
    this.client = new OidcClient({
      authority: config.issuer_url,
      client_id: config.client_id,
      redirect_uri: appUrl(CALLBACK_PATH),
      post_logout_redirect_uri: appUrl(SIGNED_OUT_PATH),
      response_type: 'code',
      // The scopes the server names. No offline_access: the page's session
      // lasts as long as the tab and the provider's own session, and a
      // reload goes back through the provider.
      scope: (config.scopes?.length ? config.scopes : ['openid']).join(' '),
      loadUserInfo: false,
      stateStore: new WebStorageStateStore({
        store: window.sessionStorage,
        prefix: PENDING_SIGNIN_PREFIX,
      }),
    });
  }

  /** The URL of the provider's sign-in page, for a sign-in that comes back to returnTo. */
  async signInUrl(returnTo: string): Promise<string> {
    const state: SignInState = { returnTo };
    const request = await this.client.createSigninRequest({ state });
    return request.url;
  }

  /**
   * Finishes the sign-in the provider redirected back with (url is the
   * callback's URL): checks the state, swaps the code for tokens with the
   * PKCE verifier, and forgets every sign-in in progress.
   */
  async complete(url: string): Promise<{ session: Session; returnTo: string }> {
    try {
      const response = await this.client.processSigninResponse(url);
      const state = response.userState as Partial<SignInState> | undefined;
      return {
        session: toSession(response),
        returnTo: typeof state?.returnTo === 'string' ? state.returnTo : '/',
      };
    } finally {
      clearPendingSignIns();
    }
  }

  /**
   * A session with a new access token from the refresh token, or null when
   * there is no refresh token or the provider refuses it. Callers at the
   * same time share one renewal.
   */
  renew(session: Session): Promise<Session | null> {
    if (!session.refreshToken) return Promise.resolve(null);
    if (!this.renewal) {
      const refreshToken = session.refreshToken;
      // biome-ignore lint/correctness/useHookAtTopLevel: not a React hook; oidc-client-ts names its refresh-token grant so.
      this.renewal = this.client
        .useRefreshToken({
          // RefreshState is only a type at run time (3.5.0 does not
          // export the class), so the state is a plain object of its shape.
          state: {
            refresh_token: refreshToken,
            id_token: session.idToken,
            session_state: null,
            profile: {} as RefreshState['profile'],
          } as RefreshState,
        })
        .then((response) => {
          const next = toSession(response);
          return {
            ...next,
            refreshToken: next.refreshToken ?? refreshToken,
            idToken: next.idToken ?? session.idToken,
          };
        })
        .catch(() => null)
        .finally(() => {
          this.renewal = null;
        });
    }
    return this.renewal;
  }

  /**
   * The URL that ends the session at the provider, when it advertises an
   * end-session endpoint, or null. It comes back to the sign-in screen.
   */
  async endSessionUrl(session: Session | null): Promise<string | null> {
    try {
      const endpoint =
        await this.client.metadataService.getEndSessionEndpoint();
      if (!endpoint) return null;
      const request = await this.client.createSignoutRequest({
        id_token_hint: session?.idToken,
      });
      return request.url;
    } catch {
      return null;
    }
  }
}

function toSession(response: SigninResponse): Session {
  return {
    kind: 'oidc',
    accessToken: response.access_token,
    refreshToken: response.refresh_token,
    idToken: response.id_token,
    expiresAt: response.expires_at,
  };
}

/** Removes every sign-in in progress from sessionStorage. */
export function clearPendingSignIns(): void {
  const keys: string[] = [];
  for (let i = 0; i < window.sessionStorage.length; i++) {
    const key = window.sessionStorage.key(i);
    if (key?.startsWith(PENDING_SIGNIN_PREFIX)) keys.push(key);
  }
  for (const key of keys) window.sessionStorage.removeItem(key);
}
