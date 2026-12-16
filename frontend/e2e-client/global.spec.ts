// The frame's global pieces (part 10 of
// https://github.com/nebari-dev/nebi/issues/740) against a real nebi-web:
// the page tour and its prompt, the Help menu, the theme, and the toasts
// of the jobs this window starts. The stand-in pixi
// (internal/client/sdk/exec/fakepixi) holds an install while the project's
// folder has .e2e-hold, and fails it once .e2e-fail is there.
import { rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { Locator, Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, type Nebi, test } from './fixtures';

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

// Every spec shares one nebi-web, and shell.spec.ts expects no projects.
const made: { id: string; dir: string }[] = [];
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  for (const { id, dir } of made.splice(0)) {
    rmSync(path.join(dir, '.e2e-hold'), { force: true });
    rmSync(path.join(dir, '.e2e-fail'), { force: true });
    // A job that is still ending keeps the project busy for a moment.
    await expect
      .poll(async () => (await client.delete(`projects/${id}`)).status(), {
        timeout: 30_000,
      })
      .toBe(204);
  }
});

/** A project with its first version, and its folder. */
async function project(nebi: Nebi, name: string) {
  const { project, job } = await nebi.createProject(name);
  await nebi.waitForJob(job.id);
  const client = await nebi.api();
  const detail = (await (await client.get(`projects/${project.id}`)).json()) as {
    path: string;
  };
  made.push({ id: project.id, dir: detail.path });
  return { ...project, dir: detail.path };
}

/** The toast whose title is title, in the Notifications region. */
function toast(page: Page, title: string | RegExp): Locator {
  return page
    .getByRole('region', { name: /Notifications/ })
    .locator('[data-slot="toast"]')
    .filter({ hasText: title });
}

test('the project page tour: the prompt, each step, and Help', async ({
  page,
  nebi,
}) => {
  const p = await project(nebi, 'e2e-global-tour');
  await nebi.signIn(page, { tours: true });

  // No tour on the projects list.
  await page.getByRole('button', { name: 'Help' }).click();
  await expect(
    page.getByRole('menuitem', { name: 'No tour for this page yet' }),
  ).toHaveAttribute('aria-disabled', 'true');
  await expect(
    page.getByRole('menuitem', { name: /^Docs/ }),
  ).toHaveAttribute('href', 'https://github.com/nebari-dev/nebi');
  await page.keyboard.press('Escape');

  // The first visit to a project page asks.
  await page.goto(`/projects/${p.id}`);
  const prompt = page.getByRole('dialog', { name: 'New to Nebi projects?' });
  await expect(prompt).toBeVisible();
  await expect(prompt).toContainText(
    'Take a 1-minute tour of this page: versions, installing, sharing and publishing.',
  );
  await expectNoCriticalOrSeriousA11yViolations(page);
  await prompt.getByRole('button', { name: 'Start tour' }).click();

  // The steps whose element is on the page. Not linked to a server, the
  // project offers no Share, so that step is left out; not installed,
  // step 2 points at Install.
  const steps = [
    'Every change is a new version',
    'One version is installed at a time',
    'Change packages with a new version',
    'Push sends your versions to the server',
    'Publish sends a version to a registry',
  ];
  for (const [i, title] of steps.entries()) {
    const step = page.getByRole('dialog', { name: title });
    await expect(step).toBeVisible();
    await expect(step).toContainText(`${i + 1} of ${steps.length}`);
    await expect(step.getByRole('button', { name: 'Next' })).toBeFocused();
    if (i === 0) await expectNoCriticalOrSeriousA11yViolations(page);
    await page.keyboard.press('ArrowRight');
  }
  const last = page.getByRole('dialog', { name: 'Come back anytime' });
  await expect(last).toBeVisible();
  await last.getByRole('button', { name: 'Done' }).click();
  await expect(last).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Help' })).toBeFocused();
  expect(
    await page.evaluate(() => window.localStorage.getItem('nebi:tourSeen')),
  ).toBe('project');

  // Seen: no prompt on the next visit; Help starts it again.
  await page.reload();
  await expect(
    page.getByRole('heading', { level: 1, name: 'e2e-global-tour' }),
  ).toBeVisible();
  await page.getByRole('button', { name: 'Help' }).click();
  await page.getByRole('menuitem', { name: 'Take the page tour' }).click();
  await expect(
    page.getByRole('dialog', { name: 'Every change is a new version' }),
  ).toBeVisible();
  await expect(prompt).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('the theme: the menu, what it stores, and the icon', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  await page.emulateMedia({ colorScheme: 'light' });
  const button = page.getByRole('button', { name: 'Theme' });
  await expect(button.locator('svg')).toHaveClass(/lucide-monitor/);

  await button.click();
  const menu = page.getByRole('menu');
  await expect(menu).toContainText('Theme');
  await menu.getByRole('menuitemradio', { name: 'Dark mode' }).click();
  await expect(page.locator('html')).toHaveClass(/dark/);
  await expect(button.locator('svg')).toHaveClass(/lucide-moon/);
  await page.keyboard.press('Escape');
  expect(
    await page.evaluate(() => window.localStorage.getItem('nebi:themeMode')),
  ).toBe('dark');

  // It lasts across a reload, ahead of the first paint.
  await page.reload();
  await expect(page.locator('html')).toHaveClass(/dark/);
  await expectNoCriticalOrSeriousA11yViolations(page);

  await button.click();
  await menu.getByRole('menuitemradio', { name: 'Light mode' }).click();
  await expect(page.locator('html')).not.toHaveClass(/dark/);
  await expect(button.locator('svg')).toHaveClass(/lucide-sun/);
  await menu.getByRole('menuitemradio', { name: 'System mode' }).click();
  await page.keyboard.press('Escape');
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect(page.locator('html')).toHaveClass(/dark/);
  await expect(button.locator('svg')).toHaveClass(/lucide-monitor/);
  expect(problems).toEqual([]);
});

test('the toasts of a job: running with Cancel, cancelled, finished with Open project, failed with View job', async ({
  page,
  nebi,
}) => {
  const p = await project(nebi, 'e2e-global-toasts');
  await nebi.signIn(page);
  const row = page
    .getByRole('row')
    .filter({ has: page.getByRole('link', { name: p.name, exact: true }) });

  // Running: the loading toast with Cancel. Cancelled: no action.
  writeFileSync(path.join(p.dir, '.e2e-hold'), '');
  await row.getByRole('button', { name: 'Install', exact: true }).click();
  const running = toast(page, `Installing ${p.name}…`);
  await expect(running).toBeVisible();
  await expectNoCriticalOrSeriousA11yViolations(page);
  await running.getByRole('button', { name: 'Cancel' }).click();
  const cancelled = toast(page, 'Job cancelled');
  await expect(cancelled).toContainText(
    `Install on ${p.name}. Nothing changed.`,
  );
  await expect(cancelled.getByRole('button', { name: 'View job' })).toHaveCount(
    0,
  );
  await expect(cancelled.getByRole('button', { name: 'Cancel' })).toHaveCount(0);
  await cancelled.getByRole('button', { name: 'Dismiss' }).click();
  await expect(cancelled).toHaveCount(0);

  // Finished: the screen's words, and Open project.
  rmSync(path.join(p.dir, '.e2e-hold'), { force: true });
  await row.getByRole('button', { name: 'Install', exact: true }).click();
  const done = toast(page, 'Version installed');
  await expect(done).toBeVisible();
  await expect(done.getByRole('button', { name: 'View job' })).toHaveCount(0);
  await done.getByRole('button', { name: 'Open project' }).click();
  await expect(page).toHaveURL(new RegExp(`/projects/${p.id}$`));
  await expect(
    page.getByRole('heading', { level: 1, name: p.name }),
  ).toBeVisible();
  await done.getByRole('button', { name: 'Dismiss' }).click();

  // Failed: the screen's title, no raw message, and View job.
  await page.goto('/projects');
  await row.getByRole('button', { name: 'Uninstall', exact: true }).click();
  await page
    .getByRole('dialog')
    .getByRole('button', { name: 'Uninstall', exact: true })
    .click();
  const uninstalled = toast(page, 'Version uninstalled');
  await expect(uninstalled).toBeVisible();
  // A toast's close control shows once the stack is hovered.
  await uninstalled.hover();
  await uninstalled.getByRole('button', { name: 'Dismiss' }).click();
  await expect(uninstalled).toHaveCount(0);
  await expect(
    row.getByRole('button', { name: 'Install', exact: true }),
  ).toBeVisible();
  writeFileSync(path.join(p.dir, '.e2e-hold'), '');
  writeFileSync(path.join(p.dir, '.e2e-fail'), '');
  await row.getByRole('button', { name: 'Install', exact: true }).click();
  const failed = toast(page, 'Version couldn’t install');
  await expect(failed).toBeVisible();
  await expect(failed).toContainText(
    'A package download failed while installing.',
  );
  await expect(failed).not.toContainText('exit status');
  // An error toast is announced through Base UI's role="alert" copy, and
  // the toast itself is aria-hidden: find its action by its text.
  await failed.hover();
  await failed.locator('button', { hasText: 'View job' }).click();
  await expect(page).toHaveURL(/\/jobs\/[^/]+$/);
  await expect(
    page.getByRole('heading', { level: 1, name: 'Install' }),
  ).toBeVisible();
  // The failed install's toast and page are the one expected error.
  expect(problems).toEqual([]);
});
