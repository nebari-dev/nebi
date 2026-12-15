// The client app's shell, served by a real nebi-web built from the tree,
// with a real team server (see fixtures.ts and global-setup.ts).
import type { Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, test } from './fixtures';

// Every console error and uncaught error of the page, and every 404, such
// as a resource or inline style the CSP refused, fails the test.
const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  // The stand-in pixi writes an empty pixi.lock, so the project page's
  // request for the resolved packages is refused (invalid_lock, 422). That
  // one is expected; any other 422 is a problem.
  page.on('console', (message) => {
    if (message.type() === 'error' && !message.text().includes('status of 422')) {
      problems.push(message.text());
    }
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() === 404) problems.push(`404 ${response.url()}`);
    if (response.status() === 422 && !/\/packages(\?|$)/.test(response.url())) {
      problems.push(`422 ${response.url()}`);
    }
  });
});

/** Everything the page stored: web storage and the cookies it can read. */
async function storedByThePage(page: Page): Promise<string> {
  return page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, document.cookie]),
  );
}

test('sign in, the frame, each area, deep links, and the end of the session', async ({
  page,
  nebi,
}) => {
  // The one-time URL signs the browser in and lands on /projects.
  await nebi.signIn(page);
  const banner = page.getByRole('banner');
  await expect(banner.getByRole('link', { name: 'Nebi home' })).toBeVisible();
  await expect(
    page.getByRole('heading', { level: 1, name: 'Projects' }),
  ).toBeVisible();
  await expect(
    page.getByRole('heading', { name: 'No projects yet' }),
  ).toBeVisible();
  await expect(
    page.getByRole('button', { name: 'Connect to server' }).or(
      page.getByRole('link', { name: 'Connect to server' }),
    ),
  ).toBeVisible();
  // Not connected: no server pill.
  await expect(banner.getByRole('link', { name: /^Connected to/ })).toHaveCount(0);

  // Each area of the top bar.
  const nav = banner.getByRole('navigation');
  for (const [area, heading] of [
    ['Server', 'Server'],
    ['Registries', 'Registries'],
    ['Jobs', 'Jobs'],
    ['Projects', 'Projects'],
  ] as const) {
    await nav.getByRole('link', { name: area }).click();
    await expect(page).toHaveURL(new RegExp(`/${area.toLowerCase()}$`));
    await expect(
      page.getByRole('heading', { level: 1, name: heading }),
    ).toBeVisible();
    await expect(nav.getByRole('link', { name: area })).toHaveAttribute(
      'aria-current',
      'page',
    );
  }

  // A project made through the API, and deep links to it and its job.
  const { project, job } = await nebi.createProject('e2e-shell');
  await nebi.waitForJob(job.id);
  await page.goto(`/projects/${project.id}`);
  await expect(
    page.getByRole('heading', { level: 1, name: 'e2e-shell' }),
  ).toBeVisible();
  await page.goto(`/jobs/${job.id}`);
  await expect(
    page.getByRole('heading', { level: 1, name: 'Create project' }),
  ).toBeVisible();
  await page.goto('/projects');
  await expect(page.getByRole('link', { name: 'e2e-shell' })).toBeVisible();

  // A removed route is not found, inside the frame.
  await page.goto('/settings');
  await expect(
    page.getByRole('heading', { level: 1, name: 'Page not found' }),
  ).toBeVisible();

  // Connected to the team server: the pill shows its host.
  await nebi.connectToTeamServer('e2e.user');
  await page.goto('/projects');
  const host = new URL(nebi.state.teamServerUrl).host;
  await expect(
    banner.getByRole('link', {
      name: `Connected to ${host}. Open the Server page`,
    }),
  ).toBeVisible();

  // The page never stored a token: nebi-web's session is an HttpOnly cookie.
  const token = nebi.state.signInUrl.split('token=')[1];
  expect(await storedByThePage(page)).not.toContain(token);
  expect(problems).toEqual([]);

  // nebi-web restarts: its new token no longer matches the page's cookie,
  // so the next request ends the session, with no retry.
  await nebi.restart();
  await page.goto('/jobs');
  await expect(
    page.getByRole('heading', { name: 'This session has ended' }),
  ).toBeVisible();
  await expect(page.getByRole('banner')).toHaveCount(0);
  // The 401 of the request that found the session over is the one error.
  expect(problems.filter((p) => !p.includes('401'))).toEqual([]);

  // The new sign-in URL works again.
  await nebi.signIn(page);
  await expect(
    page.getByRole('heading', { level: 1, name: 'Projects' }),
  ).toBeVisible();
});

test('the frame passes axe in light and dark @a11y', async ({ page, nebi }) => {
  await nebi.signIn(page);
  await expect(
    page.getByRole('heading', { level: 1, name: 'Projects' }),
  ).toBeVisible();
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.reload();
    await expect(
      page.getByRole('heading', { level: 1, name: 'Projects' }),
    ).toBeVisible();
    if (theme === 'dark') {
      await expect(page.locator('html')).toHaveClass(/dark/);
    } else {
      await expect(page.locator('html')).not.toHaveClass(/dark/);
    }
    await expectNoCriticalOrSeriousA11yViolations(page);
  }
  expect(problems).toEqual([]);
});
