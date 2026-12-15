// The app frame is fixed to the viewport: the page scrolls inside it and
// the top bar never scrolls away, on every page (fix 4 of the parity
// review of https://github.com/nebari-dev/nebi/issues/740).
import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';

const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
});

// Each test deletes the projects it made (shell.spec.ts expects none).
const made: string[] = [];
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  for (const id of made.splice(0)) await client.delete(`projects/${id}`);
});

/**
 * Scrolls the page to its end, by the wheel over the page, and checks that
 * the document itself did not scroll and the top bar is still at the top.
 */
async function expectFixedFrame(page: Page, what: string, scrolls = false) {
  const banner = page.getByRole('banner');
  await expect(banner, what).toBeVisible();
  const main = page.getByRole('main');
  await main.first().hover();
  await page.mouse.wheel(0, 4000);
  const scrollTop = () =>
    page.evaluate(
      () =>
        document.querySelector('[data-slot="page-scroller"]')?.scrollTop ?? 0,
    );
  // The wheel scrolls the page's scroller, not the document. (On the
  // project page the wheel scrolls its rail or its details instead.)
  if (scrolls) await expect.poll(scrollTop, what).toBeGreaterThan(0);
  const frame = await page.evaluate(() => {
    const scroller = document.querySelector('[data-slot="page-scroller"]');
    return {
      windowScroll: window.scrollY,
      documentTaller:
        document.documentElement.scrollHeight > window.innerHeight + 1,
      scroller: scroller
        ? {
            overflows: scroller.scrollHeight > scroller.clientHeight,
            top: scroller.scrollTop,
          }
        : null,
    };
  });
  expect(frame.windowScroll, what).toBe(0);
  expect(frame.documentTaller, what).toBe(false);
  expect(frame.scroller, what).not.toBeNull();
  const box = await banner.boundingBox();
  expect(box?.y, what).toBe(0);
  return frame.scroller;
}

test('the frame stays and the page scrolls inside it, on every page', async ({
  page,
  nebi,
}) => {
  await page.setViewportSize({ width: 1280, height: 520 });
  const stamp = Date.now();
  const projects = [];
  for (const n of [1, 2, 3, 4, 5, 6]) {
    const created = await nebi.createProject(`e2e-frame-${n}-${stamp}`);
    made.push(created.project.id);
    projects.push(created);
  }
  for (const { job } of projects) await nebi.waitForJob(job.id);
  const [{ project }] = projects;
  const client = await nebi.api();
  const versions = (await (
    await client.get(`projects/${project.id}/versions`)
  ).json()) as { versions: { id: string }[] };
  const first = versions.versions[0]?.id ?? '';

  await nebi.signIn(page);
  const pages: [string, string][] = [
    ['/projects', 'the projects list'],
    ['/projects/new', 'the create page'],
    [`/projects/${project.id}`, 'the project page'],
    [`/projects/${project.id}/versions/new?from=${first}`, 'new version'],
    [
      `/projects/${project.id}/compare?base=${first}&to=${first}`,
      'compare',
    ],
    ['/jobs', 'the jobs list'],
    ['/registries', 'registries'],
    ['/server', 'server'],
  ];
  for (const [url, what] of pages) {
    await page.goto(url);
    await expect(page.getByRole('main').first(), what).toBeVisible();
    await page.waitForLoadState('networkidle');
    // The list and the create page are taller than 520px.
    const tall = url === '/projects' || url === '/projects/new';
    const scroller = await expectFixedFrame(page, what, tall);
    if (tall) expect(scroller?.overflows, what).toBe(true);
    if (url === '/projects/new' || url.includes('/versions/new')) {
      // The form's footer stays at the bottom of the viewport.
      await expect(
        page.getByRole('button', { name: 'Create and install' }),
        what,
      ).toBeInViewport({ ratio: 1 });
    }
  }

  // A new page starts at the top.
  await page.goto('/projects');
  await expectFixedFrame(page, 'the projects list');
  await page
    .getByRole('banner')
    .getByRole('navigation')
    .getByRole('link', { name: 'Jobs' })
    .click();
  await page
    .getByRole('banner')
    .getByRole('navigation')
    .getByRole('link', { name: 'Projects' })
    .click();
  await expect(
    page.getByRole('heading', { level: 1, name: 'Projects' }),
  ).toBeInViewport();

  // A dialog opened from a scrolled page is in the viewport.
  await expectFixedFrame(page, 'the projects list, again');
  const last = `e2e-frame-6-${stamp}`;
  await page
    .getByRole('button', { name: `More actions for ${last}` })
    .click();
  await page.getByRole('menuitem', { name: 'Delete project…' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete this project?' });
  await expect(dialog).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Escape');
  expect(problems).toEqual([]);
});
