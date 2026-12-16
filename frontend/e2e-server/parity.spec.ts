// Screenshots of the project list and the share dialog for the comparison
// with the prototype's "Server UI" and "Share" captures (c50-server-ui,
// x39-server-ui-row-menu, c46 to c49, x35 to x38), against a real
// nebi-server seeded with the prototype's projects. Runs only when
// NEBI_PARITY_DIR names the folder to write them to, on the root project:
//   NEBI_PARITY_DIR=/tmp/parity npx playwright test -c playwright.server.config.ts \
//     --project root e2e-server/parity.spec.ts
import { expect, type Page, test } from '@playwright/test';
import { Seeder } from './seed';

let seed: Seeder;
let mlBaseline = '';

const dir = process.env.NEBI_PARITY_DIR;

test.skip(!dir, 'set NEBI_PARITY_DIR to take the parity screenshots');
test.describe.configure({ mode: 'serial' });
test.use({ viewport: { width: 1440, height: 900 } });

test.beforeAll(async ({ playwright }, info) => {
  test.skip(info.project.name !== 'root', 'the root project only');
  const request = await playwright.request.newContext();
  seed = new Seeder(request, info.project.use.baseURL ?? '');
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
  // As in the prototype's share dialog: sam.garcia can edit, team-jatic
  // can view. The server UI's list shows no role, so the list is the same.
  mlBaseline = await seed.project({
    name: 'ml-baseline',
    owner: 'alex.kim',
    description: 'Pinned numpy below 2.1',
    shares: [
      { kind: 'user', name: 'sam.garcia', role: 'edit' },
      { kind: 'group', name: 'team-jatic', role: 'view' },
    ],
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
    // riley.chen reads the share dialog without changing it.
    shares: [view('sam.garcia'), view('riley.chen')],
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
  // Who the "jo" search finds: jordan.lee has signed in (an owner of
  // jatic-cosmos above), and joaquin.ruiz signs in, listing team-jobs.
  await seed.signIn('joaquin.ruiz', ['team-jobs']);
});

async function signIn(
  page: Page,
  user: string,
  theme: 'light' | 'dark',
  groups = '',
) {
  await page.emulateMedia({ colorScheme: theme });
  await page.goto('projects');
  await page.getByLabel('Username').fill(user);
  // The form keeps the last groups typed in this browser: always set them.
  await page.getByLabel('Groups').fill(groups);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(
    page.getByRole('heading', { name: 'Server projects' }),
  ).toBeVisible();
  await page.mouse.move(0, 0);
}

async function settle(page: Page) {
  // A popup starts its transition on the frame after it is shown.
  await page.evaluate(async () => {
    for (let frame = 0; frame < 2; frame++) {
      await new Promise(requestAnimationFrame);
    }
    await Promise.all(document.getAnimations().map((a) => a.finished));
  });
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

const ADMIN = ['admin'];
const AS_ADMIN = 'parity-admin';

/** Puts ml-baseline's shares back as the prototype has them. */
async function resetShares() {
  const user = (name: string) => seed.signIn(name);
  await seed.setAccessAs(
    AS_ADMIN,
    ADMIN,
    mlBaseline,
    'user',
    await user('alex.kim'),
    'owner',
  );
  await seed.setAccessAs(
    AS_ADMIN,
    ADMIN,
    mlBaseline,
    'user',
    await user('sam.garcia'),
    'edit',
  );
  await seed.setAccessAs(
    AS_ADMIN,
    ADMIN,
    mlBaseline,
    'group',
    await seed.groupId('team-jatic'),
    'view',
  );
  await seed.setAccessAs(
    AS_ADMIN,
    ADMIN,
    mlBaseline,
    'user',
    await user('jordan.lee'),
    null,
  );
}

async function openShare(page: Page, project: string) {
  await page
    .getByRole('group', { name: `Actions for ${project}` })
    .getByRole('button', { name: 'Share', exact: true })
    .click();
  const dialog = page.getByRole('dialog', { name: `Share ${project}` });
  await expect(dialog.getByRole('list').getByRole('listitem').first()).toBeVisible();
  return dialog;
}

for (const theme of ['light', 'dark'] as const) {
  test(`parity screenshots of the share dialog, ${theme}`, async ({ page }) => {
    await resetShares();
    // The prototype lets sam.garcia, who can edit ml-baseline, change who has
    // access; on the server only an owner or an admin can, so sam.garcia
    // signs in as an admin here.
    await signIn(page, 'sam.garcia', theme, 'admin');
    const dialog = await openShare(page, 'ml-baseline');
    await page.mouse.move(0, 0);
    await settle(page);
    await shot(page, 'share', theme);

    const menuFor = async (name: RegExp, file: string) => {
      await dialog.getByRole('button', { name }).click();
      await expect(page.getByRole('menu')).toBeVisible();
      await settle(page);
      await shot(page, file, theme);
      await page.keyboard.press('Escape');
      await expect(page.getByRole('menu')).toBeHidden();
      await page.mouse.move(0, 0);
    };
    await menuFor(/^Role for who you add/, 'share-role-menu');
    await menuFor(/^Access for team-jatic/, 'share-role-menu-group-row');
    await menuFor(/^Access for sam\.garcia/, 'share-role-menu-user-row');

    await dialog
      .getByRole('combobox', { name: 'Add people or groups' })
      .fill('jo');
    await expect(
      page.getByRole('option', { name: 'team-jobs Group' }),
    ).toBeVisible();
    await settle(page);
    await shot(page, 'share-suggestions', theme);
    await page.getByRole('option', { name: 'jordan.lee', exact: true }).click();
    await page.mouse.move(0, 0);
    await settle(page);
    await shot(page, 'share-picked', theme);

    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    const toasts = page.getByRole('region', { name: 'Notifications' });
    await expect(toasts).toContainText('jordan.lee can now view this project.');
    await page.mouse.move(0, 0);
    await settle(page);
    await shot(page, 'share-toast-added', theme);

    await dialog.getByRole('button', { name: /^Access for team-jatic/ }).click();
    await page.getByRole('menuitemcheckbox', { name: /^Can edit/ }).click();
    await expect(toasts).toContainText('team-jatic can now edit ml-baseline.');
    await settle(page);
    await shot(page, 'share-toast-role-changed', theme);
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toBeHidden();

    await dialog.getByRole('button', { name: /^Access for team-jatic/ }).click();
    await page.getByRole('menuitem', { name: 'Remove access' }).click();
    await expect(toasts).toContainText(
      'team-jatic can no longer open ml-baseline.',
    );
    await page.mouse.move(0, 0);
    await settle(page);
    await shot(page, 'share-toast-removed', theme);

    // Not in the prototype: a refusal on a row. sam.garcia and alex.kim own
    // ml-baseline; alex.kim leaves while the dialog is open, and sam.garcia
    // then lowers their own role.
    await resetShares();
    await seed.setAccessAs(
      AS_ADMIN,
      ADMIN,
      mlBaseline,
      'user',
      await seed.signIn('sam.garcia'),
      'owner',
    );
    await page.reload();
    await signIn(page, 'sam.garcia', theme);
    const owned = await openShare(page, 'ml-baseline');
    await expect(
      owned.getByRole('button', { name: 'Access for alex.kim: Owner' }),
    ).toBeVisible();
    await seed.setAccessAs(
      'alex.kim',
      [],
      mlBaseline,
      'user',
      await seed.signIn('alex.kim'),
      null,
    );
    await owned
      .getByRole('button', { name: 'Access for sam.garcia: Owner' })
      .click();
    await page.getByRole('menuitemcheckbox', { name: /^Can edit/ }).click();
    await expect(owned.getByRole('alert')).toBeVisible();
    // sam.garcia is the last owner now: the row has no menu any more.
    await expect(page.getByRole('menu')).toBeHidden();
    await page.mouse.move(0, 0);
    await settle(page);
    await shot(page, 'share-row-error', theme);
    await resetShares();

    // Not in the prototype: who cannot change access reads the list. Not
    // sam.garcia: the server applies a token it has seen in the last five
    // minutes from its cache, and sam.garcia's plain token would keep the
    // admin group of the token above.
    await page.reload();
    await signIn(page, 'riley.chen', theme);
    await openShare(page, 'oci-test');
    await page.mouse.move(0, 0);
    await settle(page);
    await shot(page, 'share-read-only', theme);
  });
}
