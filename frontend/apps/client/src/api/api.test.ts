import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { HttpResponse, http } from 'msw';
import { describe, expect, it, vi } from 'vitest';
import { server } from '@/test/msw';
import { api } from '@/test/render';
import { ApiError } from './errors';
import { onSessionEnded, request } from './http';
import { jobsApi } from './jobs';
import { projectsApi } from './projects';
import { systemApi } from './system';

const repo = path.resolve(__dirname, '../../../../..');

describe('the API modules', () => {
  it('have a typed function for every operation of the client API', () => {
    const spec = JSON.parse(
      readFileSync(
        path.join(repo, 'internal/client/api/openapi/clientapi_swagger.json'),
        'utf8',
      ),
    ) as { paths: Record<string, Record<string, unknown>> };
    // Each function names its operation in its doc comment: "GET /jobs".
    const sources = readdirSync(__dirname)
      .filter(
        (f) =>
          f.endsWith('.ts') && !f.includes('.test.') && f !== 'schema.gen.ts',
      )
      .map((f) => readFileSync(path.join(__dirname, f), 'utf8'))
      .join('\n');
    const missing: string[] = [];
    let count = 0;
    for (const [route, operations] of Object.entries(spec.paths)) {
      for (const method of Object.keys(operations)) {
        count += 1;
        const op = `${method.toUpperCase()} ${route}`;
        if (!sources.includes(op)) missing.push(op);
      }
    }
    expect(count).toBeGreaterThan(70);
    expect(missing).toEqual([]);
  });
});

describe('request', () => {
  it('sends same-origin requests under the base path, with no credential of its own', async () => {
    window.__NEBI_BASE_PATH__ = '/nebi';
    let seen: Request | undefined;
    server.use(
      http.get('*/nebi/api/v1/projects', ({ request }) => {
        seen = request;
        return HttpResponse.json({ projects: [] });
      }),
    );
    await projectsApi.list();
    expect(new URL(seen?.url ?? '').pathname).toBe('/nebi/api/v1/projects');
    expect(seen?.headers.get('authorization')).toBeNull();
    expect(seen?.credentials).toBe('same-origin');
  });

  it('encodes path parameters and query values', async () => {
    let url = '';
    server.use(
      http.get(api('/jobs'), ({ request }) => {
        url = request.url;
        return HttpResponse.json({ jobs: [] });
      }),
    );
    await jobsApi.list({ status: 'running', project_id: 'a b' });
    expect(new URL(url).search).toBe('?status=running&project_id=a+b');
  });

  it('throws the API’s refusal as an ApiError with code, message and details', async () => {
    server.use(
      http.post(api('/projects'), () =>
        HttpResponse.json(
          {
            error: {
              code: 'name_taken',
              message: 'a project named x exists',
              details: { field: 'name' },
            },
          },
          { status: 409 },
        ),
      ),
    );
    const error = await projectsApi.create({ name: 'x' }).catch((e) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(error).toMatchObject({
      status: 409,
      code: 'name_taken',
      message: 'a project named x exists',
      details: { field: 'name' },
    });
  });

  it('throws network_error when nothing answers', async () => {
    server.use(http.get(api('/version'), () => HttpResponse.error()));
    const error = await request('/version').catch((e) => e);
    expect(error).toMatchObject({ status: 0, code: 'network_error' });
  });

  it('ends the session on a 401', async () => {
    const ended = vi.fn();
    onSessionEnded(ended);
    server.use(
      http.get(api('/version'), () =>
        HttpResponse.json(
          { error: { code: 'unauthorized', message: 'x', details: {} } },
          { status: 401 },
        ),
      ),
    );
    await request('/version').catch(() => {});
    expect(ended).toHaveBeenCalledOnce();
  });

  it('answers null for a 204 of the native dialogs (cancelled)', async () => {
    server.use(
      http.post(
        api('/desktop/pick-folder'),
        () => new HttpResponse(null, { status: 204 }),
      ),
    );
    expect(await systemApi.pickFolder()).toBeNull();
  });
});
