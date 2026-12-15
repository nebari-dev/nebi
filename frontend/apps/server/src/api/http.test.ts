import { HttpResponse, http } from 'msw';
import { describe, expect, it } from 'vitest';
import { server } from '@/test/msw';
import { ApiError } from './errors';
import { request } from './http';

const api = () => `${window.location.origin}/api/v1`;

describe('request', () => {
  it('throws the API refusal as an ApiError', async () => {
    server.use(
      http.get(`${api()}/projects`, () =>
        HttpResponse.json(
          {
            error: {
              code: 'invalid_parameter',
              message: 'limit is out of range',
              details: { parameter: 'limit' },
            },
          },
          { status: 422 },
        ),
      ),
    );
    const error = await request('/projects', { query: { limit: 0 } }).catch(
      (e: unknown) => e,
    );
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      status: 422,
      code: 'invalid_parameter',
      message: 'limit is out of range',
      details: { parameter: 'limit' },
    });
  });

  it('says network_error when the answer is not in the API format', async () => {
    server.use(
      http.get(
        `${api()}/projects`,
        () => new HttpResponse('bad gateway', { status: 502 }),
      ),
    );
    await expect(request('/projects')).rejects.toMatchObject({
      status: 502,
      code: 'network_error',
    });
    server.use(http.get(`${api()}/projects`, () => HttpResponse.error()));
    await expect(request('/projects')).rejects.toMatchObject({
      status: 0,
      code: 'network_error',
    });
  });

  it('sends the query, and no token when nobody is signed in', async () => {
    let seen: Request | undefined;
    server.use(
      http.get(`${api()}/projects`, ({ request: r }) => {
        seen = r;
        return HttpResponse.json({ projects: [], next_cursor: '' });
      }),
    );
    await request('/projects', { query: { limit: 5, cursor: undefined } });
    expect(new URL(seen?.url ?? '').search).toBe('?limit=5');
    expect(seen?.headers.get('Authorization')).toBeNull();
  });
});
