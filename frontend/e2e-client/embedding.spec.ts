// Embedding (https://github.com/nebari-dev/nebi/issues/740 part 11,
// https://github.com/nebari-dev/nebi/issues/746 part 2) against a second,
// real nebi-web started with --base-path /nebi and two allowed origins,
// the host that frames it through its own reverse proxy, and a page of a
// site that is not allowed (embedding-host.ts says what each is and what
// the proxy stand-in does and does not prove). The suite's own nebi-web,
// started with no embedding setting, shows that embedding is off by
// default.
import { rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { type APIRequestContext, type Page, request } from '@playwright/test';
import {
  BASE_PATH,
  EMBED_HOST_PORT,
  EMBED_WEB_PORT,
  type Embedded,
  HOST_ORIGIN,
  NAMED_ORIGIN,
  OTHER_ORIGIN,
  rawRequest,
  startEmbedded,
  WEB_ORIGIN,
} from './embedding-host';
import { expect, test } from './fixtures';

let embedded: Embedded;
test.beforeAll(async () => {
  embedded = await startEmbedded();
});
test.afterAll(async () => {
  await embedded?.stop();
});

// Every console error and uncaught error of the page, and every 404, fails
// a test, except the refusals a test makes on purpose (allowed()).
const problems: string[] = [];
test.beforeEach(async ({ page }) => {
  problems.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() === 404) problems.push(`404 ${response.url()}`);
  });
  // The page tour counts as seen in every document, framed or not, so its
  // prompt covers no page (TOUR_SEEN_KEY of apps/client/src/lib/preferences.ts).
  await page.addInitScript(() => {
    try {
      window.localStorage.setItem('nebi:tourSeen', 'project');
    } catch {
      // A page with no storage, such as a refused frame's error page.
    }
  });
});

const contexts: APIRequestContext[] = [];
test.afterEach(async () => {
  for (const context of contexts.splice(0)) await context.dispose();
});

/** The client API of the embedded nebi-web, as the CLI calls it. */
async function api(): Promise<APIRequestContext> {
  const context = await request.newContext({
    baseURL: `${WEB_ORIGIN}${BASE_PATH}/api/v1/`,
    extraHTTPHeaders: { Authorization: `Bearer ${embedded.token()}` },
  });
  contexts.push(context);
  return context;
}

interface Job {
  id: string;
  status: string;
  type: string;
}

async function json<T>(answer: Awaited<ReturnType<APIRequestContext['get']>>) {
  expect(answer.ok(), await answer.text()).toBe(true);
  return (await answer.json()) as T;
}

async function waitForJob(client: APIRequestContext, id: string) {
  await expect
    .poll(async () => (await json<Job>(await client.get(`jobs/${id}`))).status, {
      timeout: 30_000,
    })
    .toBe('completed');
}

/** A project with its first version, on the embedded nebi-web. */
async function makeProject(client: APIRequestContext, name: string) {
  const { project, job } = await json<{ project: { id: string }; job: Job }>(
    await client.post('projects', {
      data: {
        name,
        description: 'First version',
        spec: {
          platforms: ['linux-64'],
          channels: ['conda-forge'],
          packages: [{ name: 'python', operator: '>=', constraint: '3.11' }],
        },
      },
    }),
  );
  await waitForJob(client, job.id);
  const detail = await json<{ path: string }>(await client.get(`projects/${project.id}`));
  const { versions } = await json<{ versions: { id: string }[] }>(
    await client.get(`projects/${project.id}/versions`),
  );
  return { id: project.id, dir: detail.path, versionId: versions[0].id };
}

/**
 * Records every request of the page (its frames too) to origin that leaves
 * the base path, but for the host page itself.
 */
function requestsOutsideBasePath(page: Page, origin: string) {
  const outside: string[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (url.protocol === 'data:' || url.protocol === 'blob:') return;
    if (url.origin !== origin || url.pathname === '/host.html') return;
    if (url.pathname !== BASE_PATH && !url.pathname.startsWith(`${BASE_PATH}/`)) {
      outside.push(req.url());
    }
  });
  return outside;
}

/** The frame the host page shows. */
function nebiFrame(page: Page) {
  return page.frameLocator('iframe[title="Nebi"]');
}

/** Whether a frame of the page was refused: Chrome shows its error page in it. */
async function frameRefused(page: Page, url: string) {
  await expect
    .poll(() => page.frames().map((f) => f.url()), { timeout: 10_000 })
    .toContain('chrome-error://chromewebdata/');
  expect(page.frames().map((f) => f.url())).not.toContain(url);
}

test('under a base path: the sign-in, every route by its URL, the log stream and the downloads stay under it', async ({
  page,
}) => {
  const client = await api();
  const project = await makeProject(client, 'e2e-embed-routes');
  rmSync(path.join(project.dir, '.e2e-hold'), { force: true });
  const outside = requestsOutsideBasePath(page, WEB_ORIGIN);

  // The sign-in URL nebi-web prints is under the base path; its cookie is
  // scoped to the base path, and the page cannot read it.
  expect(embedded.signInUrl).toMatch(
    new RegExp(`^${WEB_ORIGIN}${BASE_PATH}/\\?token=`),
  );
  await page.goto(embedded.signInUrl);
  await expect(page).toHaveURL(`${WEB_ORIGIN}${BASE_PATH}/projects`);
  await expect(page.getByRole('heading', { level: 1, name: 'Projects' })).toBeVisible();
  const cookies = await page.context().cookies();
  expect(cookies).toHaveLength(1);
  expect(cookies[0]).toMatchObject({
    name: `nebi_session_${EMBED_WEB_PORT}`,
    path: BASE_PATH,
    httpOnly: true,
    sameSite: 'Strict',
  });
  expect(await page.evaluate(() => document.cookie)).toBe('');

  // A job that runs while its page is open: its log is streamed.
  writeFileSync(path.join(project.dir, '.e2e-hold'), '');
  const install = await json<{ job: Job }>(
    await client.post(`projects/${project.id}/install`, { data: {} }),
  );
  try {
    const routes: [string, string | RegExp][] = [
      ['/projects', 'Projects'],
      ['/projects/new', 'New project'],
      [`/projects/${project.id}`, 'e2e-embed-routes'],
      [`/projects/${project.id}/versions/${project.versionId}`, 'e2e-embed-routes'],
      [`/projects/${project.id}/versions/new`, /./],
      [`/projects/${project.id}/compare`, /./],
      ['/jobs', 'Jobs'],
      ['/registries', 'Registries'],
      ['/server', 'Server'],
      [`/jobs/${install.job.id}`, 'Install'],
    ];
    for (const [route, heading] of routes) {
      await page.goto(`${WEB_ORIGIN}${BASE_PATH}${route}`);
      await expect(page).toHaveURL(`${WEB_ORIGIN}${BASE_PATH}${route}`);
      await expect(
        page.getByRole('heading', { level: 1, name: heading }).first(),
      ).toBeVisible();
      await expect(page.getByRole('heading', { name: 'Page not found' })).toHaveCount(0);
    }

    // The job page (the last route) follows the stream under the base path.
    const stream = page.waitForRequest((req) =>
      req.url().endsWith(`${BASE_PATH}/api/v1/jobs/${install.job.id}/logs/stream`),
    );
    await page.reload();
    await stream;
    const log = page.getByRole('log', { name: 'Job log' });
    await expect(log).toContainText('(step 2)');
    rmSync(path.join(project.dir, '.e2e-hold'), { force: true });
    await expect(page.getByText('Succeeded', { exact: true })).toBeVisible();

    // The log's download.
    const logDownload = page.waitForEvent('download');
    await page.getByRole('link', { name: 'Download' }).click();
    const logFile = await logDownload;
    expect(new URL(logFile.url()).pathname).toBe(
      `${BASE_PATH}/api/v1/jobs/${install.job.id}/logs`,
    );
    expect(await logFile.failure()).toBeNull();

    // The archive's download, from the project page.
    await page.goto(`${WEB_ORIGIN}${BASE_PATH}/projects/${project.id}`);
    const details = page.getByRole('region', { name: /^“First version” \(/ });
    await details.getByRole('button', { name: 'Files' }).click();
    const archiveDownload = page.waitForEvent('download');
    await page
      .getByRole('menuitem', { name: 'Download pixi.toml and pixi.lock (.zip)' })
      .click();
    const archive = await archiveDownload;
    expect(new URL(archive.url()).pathname).toBe(
      `${BASE_PATH}/api/v1/projects/${project.id}/versions/${project.versionId}/archive`,
    );
    expect(await archive.failure()).toBeNull();

    // A path the app does not have is its not-found page, under the base path.
    await page.goto(`${WEB_ORIGIN}${BASE_PATH}/no-such-page`);
    await expect(page.getByRole('heading', { level: 1, name: 'Page not found' })).toBeVisible();
    // The top bar's links stay under the base path.
    const bar = page.getByRole('banner');
    await expect(bar.getByRole('link', { name: 'Nebi home' })).toHaveAttribute(
      'href',
      `${BASE_PATH}/projects`,
    );
    await bar.getByRole('link', { name: 'Jobs' }).click();
    await expect(page).toHaveURL(`${WEB_ORIGIN}${BASE_PATH}/jobs`);
  } finally {
    rmSync(path.join(project.dir, '.e2e-hold'), { force: true });
  }

  // Nothing the page asked for, its assets, fonts, images, API calls, the
  // stream and the downloads, was outside the base path.
  expect(outside).toEqual([]);
  expect(problems).toEqual([]);
});

test('framed by an allowed origin through its proxy: the UI creates and installs a project and shows the log, and the host gets nebi:job-completed', async ({
  page,
}) => {
  // Three jobs, each reported within a poll of the job list (up to 10 s
  // with nothing running): the default 30 s is not enough on a slow machine.
  test.setTimeout(120_000);
  // The target of every message the frame posts to the host page. Each
  // document of the frame puts its own spy on the host's postMessage, so
  // the message still comes from the frame (its source is the frame).
  await page.addInitScript(() => {
    type Host = Window & { posted: unknown[]; nativePost?: Window['postMessage'] };
    if (window.parent === window) {
      (window as Host).posted = [];
      return;
    }
    const host = window.parent as Host;
    host.nativePost ??= host.postMessage;
    const native = host.nativePost as (...a: unknown[]) => void;
    host.postMessage = function (...args: unknown[]) {
      host.posted.push(args[1]);
      native.apply(host, args);
    } as Window['postMessage'];
  });
  const outside = requestsOutsideBasePath(page, HOST_ORIGIN);
  const urls: string[] = [];
  page.on('request', (req) => urls.push(req.url()));
  const forwardedBefore = embedded.forwarded.length;

  // The host opens a screen by its URL (assumption 20).
  await page.goto(`${HOST_ORIGIN}/host.html?src=${encodeURIComponent(`${BASE_PATH}/projects/new`)}`);
  const frame = nebiFrame(page);
  await expect(frame.getByRole('heading', { level: 1, name: 'New project' })).toBeVisible();

  // A write from the frame: create a project from the form.
  await frame.getByRole('textbox', { name: 'Project name' }).fill('e2e-embed-framed');
  await frame.getByRole('textbox', { name: 'Description' }).fill('Made in a frame');
  await frame.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(
    frame.getByRole('heading', { level: 1, name: 'e2e-embed-framed' }),
  ).toBeVisible();
  const projectId = await page.evaluate(() => {
    const frame = document.querySelector('iframe') as HTMLIFrameElement;
    return (frame.contentWindow as Window).location.pathname.split('/').pop() as string;
  });
  const received = () =>
    page.evaluate(
      () =>
        (window as unknown as { received: { origin: string; data: unknown; fromFrame: boolean }[] })
          .received,
    );
  const completed = (jobType: string) => ({
    origin: HOST_ORIGIN,
    data: { type: 'nebi:job-completed', jobType, status: 'completed', projectId },
    fromFrame: true,
  });
  await expect.poll(received, { timeout: 30_000 }).toEqual([completed('create')]);

  // Install from the frame, with the install held running, and follow its
  // log: the host opens the job's page by its URL, and the log is streamed
  // through the proxy.
  const client = await api();
  const detail = await json<{ path: string }>(await client.get(`projects/${projectId}`));
  writeFileSync(path.join(detail.path, '.e2e-hold'), '');
  try {
    const details = frame.getByRole('region', { name: /^“Made in a frame” \(/ });
    await details.getByRole('button', { name: 'Install' }).click();
    let installId = '';
    await expect
      .poll(async () => {
        const { jobs } = await json<{ jobs: Job[] }>(
          await client.get('jobs', { params: { project_id: projectId, type: 'install' } }),
        );
        installId = jobs[0]?.id ?? '';
        return installId;
      })
      .not.toBe('');
    await page.evaluate((src) => {
      (document.querySelector('iframe') as HTMLIFrameElement).src = src;
    }, `${BASE_PATH}/jobs/${installId}`);
    await expect(frame.getByRole('log', { name: 'Job log' })).toContainText('(step 2)');
    rmSync(path.join(detail.path, '.e2e-hold'), { force: true });
    await expect(frame.getByText('Succeeded', { exact: true })).toBeVisible();
    await expect
      .poll(received, { timeout: 30_000 })
      .toEqual([completed('create'), completed('install')]);
  } finally {
    rmSync(path.join(detail.path, '.e2e-hold'), { force: true });
  }

  // The host calls the client API itself, through the same proxy
  // (assumption 21), and starts an install as jupyterlab-launchpad does:
  // the frame reports that job too.
  const started = await page.evaluate(
    (id) =>
      (
        window as unknown as {
          callNebi: (m: string, p: string, b?: unknown) => Promise<{ status: number; body: { job: Job } }>;
        }
      ).callNebi('POST', `/projects/${id}/install`, {}),
    projectId,
  );
  expect(started.status).toBe(202);
  await expect
    .poll(received, { timeout: 30_000 })
    .toEqual([completed('create'), completed('install'), completed('install')]);

  // Each message was posted to each allowed origin by name, never to "*";
  // the one to https://hub.example.com reached no page here.
  const targets = await page.evaluate(
    () => (window as unknown as { posted: unknown[] }).posted,
  );
  expect(targets).toEqual([
    HOST_ORIGIN,
    NAMED_ORIGIN,
    HOST_ORIGIN,
    NAMED_ORIGIN,
    HOST_ORIGIN,
    NAMED_ORIGIN,
  ]);

  // The proxy changed no header but the bearer one: nebi-web saw the
  // browser's own Origin and Sec-Fetch-Site, and answered every request.
  const forwarded = embedded.forwarded.slice(forwardedBefore);
  expect(forwarded.length).toBeGreaterThan(10);
  for (const f of forwarded) {
    expect(f.status, `${f.method} ${f.path}`).toBeLessThan(400);
    if (f.origin !== undefined) expect(f.origin).toBe(HOST_ORIGIN);
    if (f.secFetchSite !== undefined) expect(f.secFetchSite).toBe('same-origin');
  }
  expect(forwarded.some((f) => f.method === 'POST' && f.origin === HOST_ORIGIN)).toBe(true);

  // No token in the page: in no response, URL, cookie or message.
  const token = embedded.token();
  expect(forwarded.filter((f) => f.leakedToken)).toEqual([]);
  expect(urls.filter((u) => u.includes(token))).toEqual([]);
  expect(await page.context().cookies()).toEqual([]);
  expect(JSON.stringify(await received())).not.toContain(token);
  expect(outside).toEqual([]);
  expect(problems).toEqual([]);
});

test('an unframed page posts nothing when a job completes', async ({ page }) => {
  await page.addInitScript(() => {
    const w = window as unknown as { posted: unknown[]; heard: unknown[] };
    w.posted = [];
    w.heard = [];
    const post = window.postMessage.bind(window) as (...a: unknown[]) => void;
    window.postMessage = (...args: unknown[]) => {
      w.posted.push(args[1]);
      post(...args);
    };
    window.addEventListener('message', (event) => w.heard.push(event.data));
  });
  // The UI opened on its own, through the proxy.
  await page.goto(`${HOST_ORIGIN}${BASE_PATH}/jobs`);
  await expect(page.getByRole('heading', { level: 1, name: 'Jobs' })).toBeVisible();
  const client = await api();
  const project = await makeProject(client, 'e2e-embed-unframed');
  const { job } = await json<{ job: Job }>(
    await client.post(`projects/${project.id}/install`, { data: {} }),
  );
  await waitForJob(client, job.id);
  // The Jobs page shows the job as succeeded: its list was read since.
  await expect(
    page.getByRole('row').filter({ hasText: 'e2e-embed-unframed' }).filter({ hasText: 'Install' })
      .getByText('Succeeded'),
  ).toBeVisible({ timeout: 20_000 });
  const seen = await page.evaluate(() => {
    const w = window as unknown as { posted: unknown[]; heard: unknown[] };
    return { posted: w.posted, heard: w.heard };
  });
  expect(seen).toEqual({ posted: [], heard: [] });
  expect(problems).toEqual([]);
});

test('a page of an origin that is not allowed can neither frame the UI nor call it', async ({
  page,
}) => {
  const client = await api();
  // Signed in to nebi-web on loopback in this browser too: the cookie is
  // sent to its address from any page of 127.0.0.1, which the other page is.
  await page.goto(embedded.signInUrl);
  await expect(page.getByRole('heading', { level: 1, name: 'Projects' })).toBeVisible();
  const forwardedBefore = embedded.forwarded.length;

  // Framing through the host's proxy, and framing nebi-web itself.
  for (const src of [`${HOST_ORIGIN}${BASE_PATH}/projects`, `${WEB_ORIGIN}${BASE_PATH}/projects`]) {
    await page.goto(`${OTHER_ORIGIN}/other.html?src=${encodeURIComponent(src)}`);
    await frameRefused(page, src);
    await expect(nebiFrame(page).getByRole('heading', { name: 'Projects' })).toHaveCount(0);
  }

  // Calls: a read and a write, through the proxy (which adds the bearer
  // header to anything) and to nebi-web on loopback (with the cookie).
  const create = JSON.stringify({
    name: 'e2e-embed-other',
    description: 'Should not exist',
    spec: { platforms: ['linux-64'], channels: ['conda-forge'], packages: [] },
  });
  const statuses: Record<string, number> = {};
  for (const base of [`${HOST_ORIGIN}${BASE_PATH}`, `${WEB_ORIGIN}${BASE_PATH}`]) {
    for (const [method, body] of [
      ['GET', undefined],
      ['POST', create],
    ] as const) {
      const url = `${base}/api/v1/projects`;
      const answer = page.waitForResponse(
        (r) => r.url() === url && r.request().method() === method,
      );
      expect(
        await page.evaluate(
          ([u, m, b]) =>
            (window as unknown as { attempt: (u: string, m: string, b?: string) => Promise<string> })
              .attempt(u, m, b ?? undefined),
          [url, method, body ?? null] as const,
        ),
      ).toBe('sent');
      statuses[`${method} ${url}`] = (await answer).status();
    }
  }
  expect(statuses).toEqual({
    [`GET ${HOST_ORIGIN}${BASE_PATH}/api/v1/projects`]: 403,
    [`POST ${HOST_ORIGIN}${BASE_PATH}/api/v1/projects`]: 403,
    [`GET ${WEB_ORIGIN}${BASE_PATH}/api/v1/projects`]: 403,
    [`POST ${WEB_ORIGIN}${BASE_PATH}/api/v1/projects`]: 403,
  });
  // nebi-web saw the other page's own Sec-Fetch-Site and Origin.
  const forwarded = embedded.forwarded
    .slice(forwardedBefore)
    .filter((f) => f.path === `${BASE_PATH}/api/v1/projects`);
  expect(forwarded.map((f) => [f.method, f.status, f.secFetchSite])).toEqual([
    ['GET', 403, 'cross-site'],
    ['POST', 403, 'cross-site'],
  ]);
  expect(forwarded[1].origin).toBe(OTHER_ORIGIN);
  const { projects } = await json<{ projects: { name: string }[] }>(await client.get('projects'));
  expect(projects.map((p) => p.name)).not.toContain('e2e-embed-other');

  // The browser reports the two framings and the four calls it refused,
  // and nothing else.
  const refused = (origin: string) =>
    `Framing '${origin}/' violates the following Content Security Policy directive: "frame-ancestors ${HOST_ORIGIN} ${NAMED_ORIGIN}". The request has been blocked.\n`;
  const forbidden = 'Failed to load resource: the server responded with a status of 403 (Forbidden)';
  expect(problems).toEqual([
    refused(HOST_ORIGIN),
    refused(WEB_ORIGIN),
    forbidden,
    forbidden,
    forbidden,
    forbidden,
  ]);
});

test('Host and Origin: what a program sends through the proxy, with the bearer header', async () => {
  const projects = `${BASE_PATH}/api/v1/projects`;
  const host = `localhost:${EMBED_HOST_PORT}`;
  // No Origin, as the CLI sends: answered.
  expect((await rawRequest(EMBED_HOST_PORT, 'GET', projects, { Host: host })).status).toBe(200);
  // The allowed origin: answered.
  expect(
    (await rawRequest(EMBED_HOST_PORT, 'GET', projects, { Host: host, Origin: HOST_ORIGIN }))
      .status,
  ).toBe(200);
  // An Origin that is not allowed: refused, for a read and for a write.
  for (const method of ['GET', 'POST']) {
    const answer = await rawRequest(EMBED_HOST_PORT, method, projects, {
      Host: host,
      Origin: OTHER_ORIGIN,
    });
    expect(answer.status, method).toBe(403);
    expect(JSON.parse(answer.body).error.code).toBe('forbidden_origin');
  }
  // A Host that is neither nebi-web's address nor an allowed origin's: refused.
  const rebound = await rawRequest(EMBED_HOST_PORT, 'GET', projects, {
    Host: `rebound.example:${EMBED_HOST_PORT}`,
  });
  expect(rebound.status).toBe(403);
  expect(JSON.parse(rebound.body).error.code).toBe('forbidden_host');
  // Outside the base path, nebi-web serves nothing.
  const outside = await rawRequest(EMBED_WEB_PORT, 'GET', '/api/v1/version', {
    Host: `127.0.0.1:${EMBED_WEB_PORT}`,
  });
  expect(outside.status).toBe(404);
  // The UI's framing headers name the allowed origins.
  const ui = await rawRequest(EMBED_HOST_PORT, 'GET', `${BASE_PATH}/projects`, { Host: host });
  expect(ui.status).toBe(200);
  expect(ui.headers['x-frame-options']).toBe('SAMEORIGIN');
  expect(ui.headers['content-security-policy']).toContain(
    `frame-ancestors ${HOST_ORIGIN} ${NAMED_ORIGIN};`,
  );
  expect(ui.headers['access-control-allow-origin']).toBeUndefined();
});

test('off by default: the suite’s nebi-web, started with no embedding setting, cannot be framed even by the host', async ({
  page,
  nebi,
}) => {
  const src = `${nebi.state.origin}/projects`;
  await page.goto(`${HOST_ORIGIN}/host.html?src=${encodeURIComponent(src)}`);
  await frameRefused(page, src);
  const port = Number(new URL(nebi.state.origin).port);
  const ui = await rawRequest(port, 'GET', '/projects', { Host: `127.0.0.1:${port}` });
  expect(ui.headers['x-frame-options']).toBe('DENY');
  expect(ui.headers['content-security-policy']).toContain("frame-ancestors 'none'");
  expect(problems).toEqual([
    `Framing '${nebi.state.origin}/' violates the following Content Security Policy directive: "frame-ancestors 'none'". The request has been blocked.\n`,
  ]);
});
