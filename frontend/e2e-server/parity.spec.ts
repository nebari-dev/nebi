// Screenshots of the project list for the comparison with the prototype's
// "Server UI" captures (c50-server-ui, x39-server-ui-row-menu), against a
// real nebi-server seeded with the prototype's projects. Runs only when
// NEBI_PARITY_DIR names the folder to write them to, on the root project:
//   NEBI_PARITY_DIR=/tmp/parity npx playwright test -c playwright.server.config.ts \
//     --project root e2e-server/parity.spec.ts
import { expect, type Page, test } from '@playwright/test';
import { Seeder } from './seed';

const dir = process.env.NEBI_PARITY_DIR;

test.skip(!dir, 'set NEBI_PARITY_DIR to take the parity screenshots');
test.describe.configure({ mode: 'serial' });
test.use({ viewport: { width: 1440, height: 900 } });

test.beforeAll(async ({ playwright }, info) => {
  test.skip(info.project.name !== 'root', 'the root project only');
  const request = await playwright.request.newContext();
  const seed = new Seeder(request, info.project.use.baseURL ?? '');
  const view = (name: string) => ({
    kind: 'user' as const,
    name,
    role: 'view' as const,
  });
  const owner = (name: string) => ({
    kind: 'user' as const,
    name,
    role: 'owner' as const,
  });
  await seed.project({
    name: 'jatic-cosmos',
    owner: 'priya.shah',
    description: 'Added torchvision 0.20',
    shares: [
      owner('jordan.lee'),
      owner('alex.kim'),
      owner('morgan.ellis'),
      view('sam.garcia'),
    ],
  });
  await seed.project({
    name: 'ml-baseline',
    owner: 'alex.kim',
    description: 'Pinned numpy below 2.1',
    shares: [view('sam.garcia')],
  });
  await seed.project({
    name: 'nebi-chat',
    owner: 'sam.garcia',
    description: 'Bumped Python to 3.12',
    versions: 3,
  });
  await seed.project({
    name: 'oci-test',
    owner: 'jordan.lee',
    description: 'Initial project creation',
    shares: [view('sam.garcia')],
  });
  await seed.project({
    name: 'oci_registry',
    owner: 'sam.garcia',
    description: 'Added scipy for the new solver',
  });
  await seed.project({
    name: 'project_1',
    owner: 'sam.garcia',
    description: 'Bumped Python to 3.12',
  });
  await request.dispose();
});

async function signIn(page: Page, user: string, theme: 'light' | 'dark') {
  await page.emulateMedia({ colorScheme: theme });
  await page.goto('projects');
  await page.getByLabel('Username').fill(user);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(
    page.getByRole('heading', { name: 'Server projects' }),
  ).toBeVisible();
  await page.mouse.move(0, 0);
}

async function settle(page: Page) {
  await page.evaluate(() =>
    Promise.all(document.getAnimations().map((a) => a.finished)),
  );
}

const shot = (page: Page, name: string, theme: string) =>
  page.screenshot({ path: `${dir}/${name}.${theme}.png` });

for (const theme of ['light', 'dark'] as const) {
  test(`parity screenshots, ${theme}`, async ({ page }) => {
    await signIn(page, 'sam.garcia', theme);
    await expect(page.getByRole('cell', { name: 'project_1', exact: true })).toBeVisible();
    await settle(page);
    await shot(page, 'list', theme);

    await page.getByRole('button', { name: 'More actions for nebi-chat' }).click();
    await expect(page.getByRole('menu')).toBeVisible();
    await settle(page);
    await shot(page, 'row-menu', theme);

    await page.getByRole('menuitem', { name: 'Delete from server…' }).click();
    const dialog = page.getByRole('dialog', {
      name: 'Delete nebi-chat from the server?',
    });
    await expect(dialog).toBeVisible();
    await settle(page);
    await shot(page, 'delete-dialog', theme);
    await dialog.getByRole('textbox').fill('nebi-chat');
    await settle(page);
    await shot(page, 'delete-dialog-confirmed', theme);
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();

    await page.getByRole('cell', { name: 'jatic-cosmos', exact: true }).hover();
    await page.getByRole('button', { name: '+2' }).hover();
    await expect(page.getByRole('tooltip')).toBeVisible();
    await settle(page);
    await shot(page, 'owners-tooltip', theme);
    await page.mouse.move(0, 0);

    await page
      .getByRole('searchbox', { name: 'Search server projects' })
      .fill('zzz');
    await settle(page);
    await shot(page, 'no-match', theme);

    await page.getByRole('button', { name: /^Account menu/ }).click();
    await page.getByRole('menuitem', { name: 'Sign out' }).click();
    await signIn(page, 'newcomer', theme);
    await expect(
      page.getByRole('cell', {
        name: 'Nothing is shared with you on this server yet.',
      }),
    ).toBeVisible();
    await settle(page);
    await shot(page, 'empty', theme);
  });
}
