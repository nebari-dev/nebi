// The server UI served by a real nebi-server (auth.type dummy), at the root
// and under server.base_path: the projects in playwright.server.config.ts.
import { expect, type Page, test } from '@playwright/test';

/** The base path of the project's server: "" or "/nebi". */
function basePathOf(baseURL: string | undefined): string {
  return new URL(baseURL ?? 'http://x').pathname.replace(/\/$/, '');
}

// Every console error and uncaught error of the page, such as a resource
// or inline style the server's CSP refused, fails the test.
const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() === 404) problems.push(`404 ${response.url()}`);
  });
});
test.afterEach(() => {
  // The 401 of GET /auth/me after sign-out is the one expected error.
  expect(problems.filter((p) => !p.includes('401'))).toEqual([]);
});

async function storedEverywhere(page: Page): Promise<string> {
  const web = await page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, document.cookie]),
  );
  const cookies = await page.context().cookies();
  return web + JSON.stringify(cookies);
}

test('sign in as a dummy user, see the projects page and sign out', async ({
  page,
  baseURL,
}) => {
  const base = basePathOf(baseURL);

  // A page without a caller sends the user to sign in.
  const response = await page.goto('projects');
  expect(response?.status()).toBe(200);
  const headers = response?.headers() ?? {};
  expect(headers['content-security-policy']).toContain("frame-ancestors 'none'");
  expect(headers['content-security-policy']).toContain("connect-src 'self';");
  expect(headers['x-frame-options']).toBe('DENY');
  expect(headers['cache-control']).toBe('no-store');

  await expect(page).toHaveURL(`${base}/login`);
  await expect(
    page.getByRole('heading', { name: /^Sign in to 127\.0\.0\.1:\d+$/ }),
  ).toBeVisible();

  await page.getByLabel('Username').fill('e2e.admin');
  await page.getByLabel('Groups').fill('admin, data');
  await page.getByRole('button', { name: 'Sign in' }).click();

  // Lands on the projects page, in the frame, as the user.
  await expect(page).toHaveURL(`${base}/projects`);
  await expect(page.getByRole('heading', { name: 'Server projects' })).toBeVisible();
  const account = page.getByRole('button', {
    name: 'Account menu, signed in as e2e.admin',
  });
  await expect(account).toBeVisible();
  await account.click();
  const menu = page.getByRole('menu');
  await expect(menu.getByText('Server admin')).toBeVisible();

  // No token in web storage or a cookie.
  expect(await storedEverywhere(page)).not.toContain('eyJ');

  await menu.getByRole('menuitem', { name: 'Sign out' }).click();
  await expect(page).toHaveURL(`${base}/login`);
  await expect(page.getByLabel('Username')).toBeVisible();

  // Signed out: a page of the app sends the user to sign in again.
  await page.goto('projects');
  await expect(page).toHaveURL(`${base}/login`);
});

test('come back to a deep link after sign-in; a reload signs in again', async ({
  page,
  baseURL,
}) => {
  const base = basePathOf(baseURL);
  await page.goto('projects/nothing-here?x=1');
  await expect(page).toHaveURL(
    `${base}/login?returnTo=${encodeURIComponent('/projects/nothing-here?x=1')}`,
  );
  await page.getByLabel('Username').fill('e2e.viewer');
  await page.getByRole('button', { name: 'Sign in' }).click();

  await expect(page).toHaveURL(`${base}/projects/nothing-here?x=1`);
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible();
  await expect(
    page.getByRole('button', { name: 'Account menu, signed in as e2e.viewer' }),
  ).toBeVisible();

  await page.getByRole('link', { name: 'Nebi server home' }).click();
  await expect(page).toHaveURL(`${base}/projects`);

  // The token was in memory only.
  await page.reload();
  await expect(page).toHaveURL(`${base}/login`);
});

test('the API keeps its JSON 404 next to the app', async ({ request, baseURL }) => {
  const base = basePathOf(baseURL);
  const origin = new URL(baseURL ?? '').origin;
  const missing = await request.get(`${origin}${base}/api/v1/no-such-route`);
  expect(missing.status()).toBe(404);
  expect((await missing.json()).error.code).toBe('not_found');

  const config = await request.get(`${origin}${base}/api/v1/auth/config`);
  expect(await config.json()).toEqual({ type: 'dummy' });

  const page = await request.get(`${origin}${base}/anything/at/all`);
  expect(page.status()).toBe(200);
  expect(page.headers()['content-type']).toContain('text/html');
});
