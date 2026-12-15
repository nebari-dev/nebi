// The share dialog of the server UI against a real nebi-server (auth.type
// dummy), at the root and under server.base_path
// (https://github.com/nebari-dev/nebi/issues/742 part 6). Each project of
// playwright.server.config.ts has its own server, seeded through the API
// with names no other test uses.
import AxeBuilder from '@axe-core/playwright';
import { expect, type Locator, type Page, test } from '@playwright/test';
import { runId, Seeder } from './seed';

// The tests build on each other: each starts from the shares the last left.
test.describe.configure({ mode: 'serial' });

const problems: string[] = [];
/** Refusals the UI asks for on purpose, as "<status> <path>". */
const refusals: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  refusals.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
  page.on('response', (response) => {
    if (response.status() >= 400) {
      refusals.push(
        `${response.status()} ${new URL(response.url()).pathname.replace(/^\/nebi/, '')}`,
      );
    }
  });
});
/** The refusals the running test expects; none unless it says so. */
let expectedRefusals: string[] = [];
test.afterEach(() => {
  // The browser logs each refused request: only the expected ones may be.
  expect(refusals).toEqual(expectedRefusals);
  expect(
    problems.filter((p) => !p.startsWith('Failed to load resource')),
  ).toEqual([]);
  expect(
    problems.filter((p) => p.startsWith('Failed to load resource')),
  ).toHaveLength(refusals.length);
  expectedRefusals = [];
});

const id = runId();
const ada = `ada-${id}`;
const bob = `bob-${id}`;
const carol = `carol-${id}`;
const root = `root-${id}`;
const team = `team-${id}`;
const shared = `share-${id}-main`;
const viewed = `share-${id}-viewed`;

let seed: Seeder;
let sharedId = '';
let viewedId = '';

test.beforeAll(async ({ playwright }, info) => {
  const request = await playwright.request.newContext();
  seed = new Seeder(request, info.project.use.baseURL ?? '');
  // People and a group the search can find: each has signed in once.
  await seed.signIn(bob);
  await seed.signIn(carol);
  await seed.groupId(team);
  sharedId = await seed.project({
    name: shared,
    owner: ada,
    description: 'Added numpy',
  });
  viewedId = await seed.project({
    name: viewed,
    owner: ada,
    description: 'Pinned python',
    shares: [
      { kind: 'user', name: carol, role: 'view' },
      { kind: 'group', name: team, role: 'edit' },
    ],
  });
});

async function signIn(page: Page, user: string, groups = '') {
  await page.goto('projects');
  await page.getByLabel('Username').fill(user);
  if (groups) await page.getByLabel('Groups').fill(groups);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(
    page.getByRole('heading', { name: 'Server projects' }),
  ).toBeVisible();
}

/** Opens the share dialog from the row's Share button. */
async function openShare(page: Page, project: string): Promise<Locator> {
  await page
    .getByRole('group', { name: `Actions for ${project}` })
    .getByRole('button', { name: 'Share', exact: true })
    .click();
  const dialog = page.getByRole('dialog', { name: `Share ${project}` });
  await expect(dialog.getByRole('list').getByRole('listitem').first()).toBeVisible();
  return dialog;
}

/** The rows of "Who has access", as their text without the avatar. */
async function accessRows(dialog: Locator): Promise<string[]> {
  return dialog
    .getByRole('list')
    .getByRole('listitem')
    .evaluateAll((rows) =>
      rows.map((li) => {
        const copy = li.cloneNode(true) as HTMLElement;
        copy.querySelector('[data-slot="avatar"]')?.remove();
        return Array.from(copy.querySelectorAll('span'))
          .filter((span) => span.children.length === 0)
          .map((span) => span.textContent?.trim())
          .concat(
            Array.from(copy.querySelectorAll('button')).map((b) =>
              b.textContent?.trim(),
            ),
          )
          .filter(Boolean)
          .join(' ');
      }),
    );
}

async function expectRows(dialog: Locator, rows: string[]) {
  await expect.poll(() => accessRows(dialog)).toEqual(rows);
}

function row(dialog: Locator, name: string): Locator {
  return dialog
    .getByRole('list')
    .getByRole('listitem')
    .filter({ hasText: name });
}

/** Types into "Add people or groups", picks the match, and shares with role. */
async function give(
  page: Page,
  dialog: Locator,
  name: string,
  role: 'Owner' | 'Can edit' | 'Can view',
) {
  await dialog
    .getByRole('combobox', { name: 'Add people or groups' })
    .fill(name);
  // A group's option reads "<name> Group"; a user's is the name alone.
  await page
    .getByRole('option', { name: name === team ? `${name} Group` : name, exact: true })
    .click();
  const current = dialog.getByRole('button', { name: /^Role for who you add/ });
  if (!(await current.textContent())?.includes(role)) {
    await current.click();
    await page
      .getByRole('menuitemcheckbox', { name: new RegExp(`^${role}`) })
      .click();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('menu')).toBeHidden();
  }
  await dialog.getByRole('button', { name: 'Share', exact: true }).click();
}

/** Picks a role, or Remove access, in the row's menu. */
async function setRole(
  page: Page,
  dialog: Locator,
  name: string,
  role: 'Owner' | 'Can edit' | 'Can view' | 'Remove access',
) {
  await row(dialog, name)
    .getByRole('button', { name: new RegExp(`^Access for ${name}`) })
    .click();
  if (role === 'Remove access') {
    await page.getByRole('menuitem', { name: 'Remove access' }).click();
    return;
  }
  await page
    .getByRole('menuitemcheckbox', { name: new RegExp(`^${role}`) })
    .click();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toBeHidden();
}

/** The toasts, in the "Notifications" region. */
function toasts(page: Page): Locator {
  return page.getByRole('region', { name: 'Notifications' });
}

/** The toast that says text. */
function toast(page: Page, text: string): Locator {
  return toasts(page).locator('[data-slot="toast"]').filter({ hasText: text });
}

/**
 * Waits for every transition on the page to end: a popup starts its own on
 * the frame after it is shown, so two frames are let go by first.
 */
async function settle(page: Page) {
  await page.evaluate(async () => {
    for (let frame = 0; frame < 2; frame++) {
      await new Promise(requestAnimationFrame);
    }
    await Promise.all(document.getAnimations().map((a) => a.finished));
  });
}

async function storedEverywhere(page: Page): Promise<string> {
  const web = await page.evaluate(() =>
    JSON.stringify([{ ...localStorage }, { ...sessionStorage }, document.cookie]),
  );
  return web + JSON.stringify(await page.context().cookies());
}

test('an owner gives a user and a group each role, changes and removes them', async ({
  page,
}) => {
  await signIn(page, ada);
  const dialog = await openShare(page, shared);
  await expect(dialog).toContainText(
    'People and groups you add can open this project on the server.',
  );
  // The only owner: no menu on ada's row.
  await expectRows(dialog, [`${ada} (you) Owner`]);
  await expect(row(dialog, ada).getByRole('button')).toHaveCount(0);

  // A user: Can view, then Can edit, then Owner.
  await give(page, dialog, bob, 'Can view');
  await expect(toasts(page)).toContainText(
    `${bob} can now view this project.`,
  );
  await expectRows(dialog, [`${ada} (you) Owner`, `${bob} Can view`]);
  await setRole(page, dialog, bob, 'Can edit');
  await expect(toasts(page)).toContainText(
    `${bob} can now edit ${shared}.`,
  );
  await setRole(page, dialog, bob, 'Owner');
  await expect(toasts(page)).toContainText(
    `${bob} is now an owner of ${shared}.`,
  );
  // Two owners: each can be changed now.
  await expect(
    row(dialog, ada).getByRole('button', { name: `Access for ${ada}: Owner` }),
  ).toBeVisible();

  // A group: Owner, then Can edit, then Can view.
  await give(page, dialog, team, 'Owner');
  await expect(toasts(page)).toContainText(
    `${team} is now an owner of this project.`,
  );
  await setRole(page, dialog, team, 'Can edit');
  await setRole(page, dialog, team, 'Can view');
  await expectRows(dialog, [
    `${ada} (you) Owner`,
    `${bob} Owner`,
    `${team} Group Can view`,
  ]);

  // Remove one, and put it back with Undo.
  await setRole(page, dialog, team, 'Remove access');
  const removed = toast(page, 'Access removed');
  await expect(removed).toContainText(`${team} can no longer open ${shared}.`);
  await expectRows(dialog, [`${ada} (you) Owner`, `${bob} Owner`]);
  await removed.hover();
  await removed.getByRole('button', { name: 'Undo' }).click();
  await expectRows(dialog, [
    `${ada} (you) Owner`,
    `${bob} Owner`,
    `${team} Group Can view`,
  ]);
  // Then remove bob for good.
  await setRole(page, dialog, bob, 'Remove access');
  await expectRows(dialog, [`${ada} (you) Owner`, `${team} Group Can view`]);
  expect(await seed.accessAs(ada, sharedId)).toEqual([
    `user:${ada}=owner`,
    `group:${team}=view`,
  ]);

  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(dialog).toBeHidden();
  expect(await storedEverywhere(page)).not.toContain('eyJ');
});

test('the last owner stays until another owner exists, and a group owner counts', async ({
  page,
}) => {
  // Refused by the server too: lowering or removing ada, the only owner.
  const adaId = await seed.signIn(ada);
  expect(
    await seed.setAccessAs(ada, [], sharedId, 'user', adaId, 'edit'),
  ).toEqual({ status: 409, code: 'last_owner' });
  expect(
    await seed.setAccessAs(root, ['admin'], sharedId, 'user', adaId, null),
  ).toEqual({ status: 409, code: 'last_owner' });

  await signIn(page, ada);
  const dialog = await openShare(page, shared);
  await expect(row(dialog, ada).getByRole('button')).toHaveCount(0);
  // The group becomes an owner: now ada can step down.
  await setRole(page, dialog, team, 'Owner');
  await expect(toasts(page)).toContainText(
    `${team} is now an owner of ${shared}.`,
  );
  await setRole(page, dialog, ada, 'Can view');
  // ada can no longer change access: the dialog is read-only, and the group,
  // the last owner, has no menu.
  await expect(dialog).toContainText(
    'Only owners and server admins can change who has access.',
  );
  await expect(
    dialog.getByRole('combobox', { name: 'Add people or groups' }),
  ).toHaveCount(0);
  await expectRows(dialog, [`${ada} (you) Can view`, `${team} Group Owner`]);
  await expect(row(dialog, team).getByRole('button')).toHaveCount(0);
  const teamId = await seed.groupId(team);
  expect(
    await seed.setAccessAs(root, ['admin'], sharedId, 'group', teamId, null),
  ).toEqual({ status: 409, code: 'last_owner' });
  // The owners column follows: the group alone.
  await dialog.getByRole('button', { name: 'Done' }).click();
  await expect(
    page.getByRole('row', { name: new RegExp(shared) }).getByRole('cell').nth(2),
  ).toHaveText(`${team} (group)`);
});

test('a Can view user sees who has access read-only, and leaves the project', async ({
  page,
}) => {
  await signIn(page, carol);
  const dialog = await openShare(page, viewed);
  await expect(dialog).toContainText(
    'Only owners and server admins can change who has access.',
  );
  await expect(
    dialog.getByRole('combobox', { name: 'Add people or groups' }),
  ).toHaveCount(0);
  await expectRows(dialog, [
    `${ada} Owner`,
    `${carol} (you) Can view`,
    `${team} Group Can edit`,
  ]);
  await expect(row(dialog, ada).getByRole('button')).toHaveCount(0);
  await expect(row(dialog, team).getByRole('button')).toHaveCount(0);
  // A call made anyway is refused by the server.
  const bobId = await seed.signIn(bob);
  expect(
    await seed.setAccessAs(carol, [], viewedId, 'user', bobId, 'view'),
  ).toEqual({ status: 403, code: 'forbidden' });

  // Their own row offers Remove access, and nothing else. After it, the list
  // is read again to learn whether a group still gives access: it is refused.
  expectedRefusals = [`403 /api/v1/projects/${viewedId}/access`];
  await row(dialog, carol)
    .getByRole('button', { name: `Access for ${carol}: Can view` })
    .click();
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitemcheckbox')).toHaveCount(0);
  await menu.getByRole('menuitem', { name: 'Remove access' }).click();
  await expect(dialog).toBeHidden();
  await expect(toasts(page)).toContainText(
    `You can no longer open ${viewed}.`,
  );
  await expect(page.getByRole('cell', { name: viewed, exact: true })).toHaveCount(0);
  // Gone on the server too.
  await page.reload();
  await signIn(page, carol);
  await expect(page.getByRole('cell', { name: viewed, exact: true })).toHaveCount(0);
  expect(await storedEverywhere(page)).not.toContain('eyJ');
});

test('an admin with no share manages access', async ({ page }) => {
  await signIn(page, root, 'admin');
  await page
    .getByRole('searchbox', { name: 'Search server projects' })
    .fill(shared);
  const dialog = await openShare(page, shared);
  await expect(dialog).toContainText(
    'People and groups you add can open this project on the server.',
  );
  await give(page, dialog, carol, 'Can edit');
  await expect(toasts(page)).toContainText(
    `${carol} can now edit this project.`,
  );
  await setRole(page, dialog, ada, 'Owner');
  await expectRows(dialog, [
    `${ada} Owner`,
    `${carol} Can edit`,
    `${team} Group Owner`,
  ]);
});

for (const theme of ['light', 'dark'] as const) {
  test(`the share dialog passes axe in ${theme} mode @a11y`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: theme });
    await signIn(page, ada);
    const dialog = await openShare(page, shared);
    await page.mouse.move(0, 0);
    await settle(page);
    const axe = () =>
      new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
        .exclude('[data-base-ui-focus-guard]')
        .analyze();
    const serious = (results: Awaited<ReturnType<typeof axe>>) =>
      results.violations
        .filter((v) => v.impact === 'critical' || v.impact === 'serious')
        .map(({ id: rule, nodes }) => ({
          rule,
          targets: nodes.map((n) => n.target),
        }));
    expect(serious(await axe())).toEqual([]);

    // With a role menu open, from the keyboard.
    await row(dialog, team)
      .getByRole('button', { name: new RegExp(`^Access for ${team}`) })
      .focus();
    await page.keyboard.press('Enter');
    const menu = page.getByRole('menu');
    await expect(menu).toBeVisible();
    await settle(page);
    expect(serious(await axe())).toEqual([]);
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    // Focus is back on the trigger.
    await expect(
      row(dialog, team).getByRole('button', {
        name: new RegExp(`^Access for ${team}`),
      }),
    ).toBeFocused();
  });
}
