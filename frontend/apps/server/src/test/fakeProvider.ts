// A fake OpenID provider on MSW, so the tests run the real oidc-client-ts
// against it: discovery, the authorization code flow with PKCE (it checks
// the code verifier against the challenge), the refresh token grant and an
// end-session endpoint. Its tokens are unsigned JWTs, which the page never
// verifies: the server does.
import { HttpResponse, http } from 'msw';

export const ISSUER = 'https://idp.test/realms/nebi';
export const CLIENT_ID = 'nebi';

function base64url(text: string): string {
  return btoa(text).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

function jwt(claims: Record<string, unknown>): string {
  return `${base64url(JSON.stringify({ alg: 'none', typ: 'JWT' }))}.${base64url(JSON.stringify(claims))}.`;
}

async function s256(verifier: string): Promise<string> {
  const digest = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(verifier),
  );
  let binary = '';
  for (const byte of new Uint8Array(digest))
    binary += String.fromCharCode(byte);
  return base64url(binary);
}

interface PendingCode {
  challenge: string;
  nonce: string | null;
  redirectUri: string;
}

export interface FakeProviderOptions {
  /** Whether discovery advertises an end-session endpoint. */
  endSession?: boolean;
  /** Whether the provider issues refresh tokens. */
  refreshTokens?: boolean;
  /** Whether the refresh token grant is refused. */
  refuseRefresh?: boolean;
}

export class FakeProvider {
  readonly options: FakeProviderOptions;
  private codes = new Map<string, PendingCode>();
  private counter = 0;
  /** Every token the provider issued. */
  readonly issued: string[] = [];
  /** The access tokens the API accepts. */
  readonly valid = new Set<string>();
  /** The bodies of the token endpoint's requests. */
  readonly tokenRequests: URLSearchParams[] = [];

  constructor(options: FakeProviderOptions = {}) {
    this.options = { endSession: true, refreshTokens: true, ...options };
  }

  private issue(kind: string, claims: Record<string, unknown> = {}): string {
    this.counter++;
    const token = jwt({ iss: ISSUER, typ: kind, n: this.counter, ...claims });
    this.issued.push(token);
    return token;
  }

  private tokens(nonce: string | null) {
    const access = this.issue('access', { sub: 'user-1' });
    this.valid.add(access);
    return {
      access_token: access,
      token_type: 'Bearer',
      expires_in: 300,
      refresh_token: this.options.refreshTokens
        ? this.issue('refresh')
        : undefined,
      id_token: this.issue('id', {
        sub: 'user-1',
        aud: CLIENT_ID,
        exp: Math.floor(Date.now() / 1000) + 300,
        iat: Math.floor(Date.now() / 1000),
        ...(nonce ? { nonce } : {}),
      }),
    };
  }

  /**
   * The user signs in at the provider: the URL the browser is sent back to
   * for the authorize URL the page sent it to.
   */
  authorize(authorizeUrl: string): string {
    const url = new URL(authorizeUrl);
    const params = url.searchParams;
    if (
      `${url.origin}${url.pathname}` !==
      `${ISSUER}/protocol/openid-connect/auth`
    ) {
      throw new Error(`not the authorize endpoint: ${authorizeUrl}`);
    }
    if (params.get('client_id') !== CLIENT_ID) throw new Error('wrong client');
    if (params.get('response_type') !== 'code')
      throw new Error('not code flow');
    if (params.get('code_challenge_method') !== 'S256')
      throw new Error('no PKCE');
    const code = `code-${++this.counter}`;
    this.codes.set(code, {
      challenge: params.get('code_challenge') ?? '',
      nonce: params.get('nonce'),
      redirectUri: params.get('redirect_uri') ?? '',
    });
    const back = new URL(params.get('redirect_uri') ?? '');
    back.searchParams.set('code', code);
    back.searchParams.set('state', params.get('state') ?? '');
    return back.toString();
  }

  /** Makes every access token issued so far expire at the API. */
  expireAccessTokens(): void {
    this.valid.clear();
  }

  handlers() {
    return [
      http.get(`${ISSUER}/.well-known/openid-configuration`, () =>
        HttpResponse.json({
          issuer: ISSUER,
          authorization_endpoint: `${ISSUER}/protocol/openid-connect/auth`,
          token_endpoint: `${ISSUER}/protocol/openid-connect/token`,
          jwks_uri: `${ISSUER}/protocol/openid-connect/certs`,
          ...(this.options.endSession
            ? {
                end_session_endpoint: `${ISSUER}/protocol/openid-connect/logout`,
              }
            : {}),
          response_types_supported: ['code'],
          code_challenge_methods_supported: ['S256'],
        }),
      ),
      http.post(
        `${ISSUER}/protocol/openid-connect/token`,
        async ({ request }) => {
          const body = new URLSearchParams(await request.text());
          this.tokenRequests.push(body);
          const refused = HttpResponse.json(
            { error: 'invalid_grant' },
            { status: 400 },
          );
          if (body.get('client_id') !== CLIENT_ID) return refused;
          if (body.get('grant_type') === 'authorization_code') {
            const pending = this.codes.get(body.get('code') ?? '');
            this.codes.delete(body.get('code') ?? '');
            if (!pending) return refused;
            if (body.get('redirect_uri') !== pending.redirectUri)
              return refused;
            if (
              (await s256(body.get('code_verifier') ?? '')) !==
              pending.challenge
            ) {
              return refused;
            }
            return HttpResponse.json(this.tokens(pending.nonce));
          }
          if (body.get('grant_type') === 'refresh_token') {
            const token = body.get('refresh_token') ?? '';
            if (this.options.refuseRefresh || !this.issued.includes(token)) {
              return refused;
            }
            const { id_token: _id, ...rest } = this.tokens(null);
            return HttpResponse.json(rest);
          }
          return refused;
        },
      ),
    ];
  }
}
