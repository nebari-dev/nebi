// A stand-in for nebi-server's API on MSW: GET /auth/config, and GET
// /auth/me answering for a dummy token or an access token of the fake
// provider, as the real server would.
import { HttpResponse, http } from 'msw';
import type { AuthConfig, CurrentUser } from '@/api/auth';
import { CLIENT_ID, type FakeProvider, ISSUER } from './fakeProvider';

const unauthorized = () =>
  HttpResponse.json(
    {
      error: {
        code: 'unauthorized',
        message:
          'the token is missing, expired or not from the server’s identity provider',
        details: {},
      },
    },
    { status: 401 },
  );

function claims(token: string): Record<string, unknown> | null {
  const parts = token.split('.');
  if (parts.length !== 3) return null;
  try {
    return JSON.parse(atob(parts[1].replace(/-/g, '+').replace(/_/g, '/')));
  } catch {
    return null;
  }
}

export interface FakeServerOptions {
  /** The base path the API is served under. */
  basePath?: string;
  /** dummy, or oidc with the fake provider. */
  provider?: FakeProvider;
  /** The groups that make a user an admin. */
  adminGroups?: string[];
  /** Whether GET /auth/config fails as a network error does. */
  unreachable?: boolean;
}

export class FakeServer {
  readonly options: FakeServerOptions;
  /** The Authorization header of every request to /auth/me. */
  readonly meRequests: (string | null)[] = [];

  constructor(options: FakeServerOptions = {}) {
    this.options = { adminGroups: ['admin'], ...options };
  }

  get config(): AuthConfig {
    return this.options.provider
      ? {
          type: 'oidc',
          issuer_url: ISSUER,
          client_id: CLIENT_ID,
          scopes: ['openid', 'profile', 'email'],
        }
      : { type: 'dummy' };
  }

  private caller(authorization: string | null): CurrentUser | null {
    const token = authorization?.startsWith('Bearer ')
      ? authorization.slice('Bearer '.length)
      : '';
    if (this.options.provider) {
      if (!this.options.provider.valid.has(token)) return null;
      return {
        id: '00000000-0000-4000-8000-000000000001',
        username: 'priya.shah',
        email: 'priya@example.com',
        avatar_url: '',
        admin: false,
      };
    }
    const found = claims(token);
    if (!found || typeof found.user !== 'string') return null;
    const groups = Array.isArray(found.groups)
      ? (found.groups as string[])
      : [];
    return {
      id: '00000000-0000-4000-8000-000000000002',
      username: found.user,
      email: '',
      avatar_url: '',
      admin: groups.some((g) => this.options.adminGroups?.includes(g)),
    };
  }

  handlers() {
    const api = `${window.location.origin}${this.options.basePath ?? ''}/api/v1`;
    return [
      http.get(`${api}/auth/config`, () =>
        this.options.unreachable
          ? HttpResponse.error()
          : HttpResponse.json(this.config),
      ),
      http.get(`${api}/auth/me`, ({ request }) => {
        const authorization = request.headers.get('Authorization');
        this.meRequests.push(authorization);
        const user = this.caller(authorization);
        return user ? HttpResponse.json(user) : unauthorized();
      }),
      ...(this.options.provider?.handlers() ?? []),
    ];
  }
}

/** The claims of the dummy token of a request to /auth/me. */
export function dummyClaims(authorization: string | null) {
  return claims(authorization?.replace(/^Bearer /, '') ?? '');
}
