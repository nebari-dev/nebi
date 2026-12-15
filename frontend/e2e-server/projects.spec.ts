// The server UI's project list against a real nebi-server (auth.type
// dummy), at the root and under server.base_path. Each project of
// playwright.server.config.ts seeds its own server through the API
// (seed.ts) with names no other test uses.
import AxeBuilder from '@axe-core/playwright';
import { expect, type Page, test } from '@playwright/test';
import { runId, Seeder } from './seed';

// The tests build on each other (the delete changes what later ones see).
test.describe.configure({ mode: 'serial' });

function basePathOf(baseURL: string | undefined): string {
  return new URL(baseURL ?? 'http://x').pathname.replace(/\/$/, '');
}

const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('console', (message) => {
    if (message.type() === 'error') problems.push(message.text());
  });
  page.on('pageerror', (error) => problems.push(error.message));
});
test.afterEach(() => {
  expect(problems).toEqual([]);
});

const id = runId();
const ada = `ada-${id}`;
const bob = `bob-${id}`;
const carol = `carol-${id}`;
const root = `root-${id}`;
const team = `team-${id}`;
const name = (suffix: string) => `e2e-${id}-${suffix}`;

test.beforeAll(async ({ playwright }, info) => {
  const baseURL = info.project.use.baseURL ?? '';
  const request = await playwright.request.newContext();
  const seed = new Seeder(request, baseURL);
  // Pushed in this order: delta is the most recent.
  await seed.project({
    name: name('alpha'),
    owner: ada,
    description: 'Added numpy',
    shares: [{ kind: 'user', name: bob, role: 'view' }],
  });
  await seed.project({
    name: name('beta'),
    owner: bob,
    description: 'Bumped pandas to 2.2',
    versions: 3,
  });
  await seed.project({
    name: name('gamma'),
    owner: ada,
    description: 'Initial project creation',
    shares: [
      { kind: 'user', name: carol, role: 'owner' },
      { kind: 'group', name: team, role: 'owner' },
    ],
  });
  await seed.project({
    name: name('delta'),
    owner: ada,
    description: 'Pinned python',
    shares: [{ kind: 'user', name: bob, role: 'edit' }],
  });
  await request.dispose();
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

/** The project names of the table's rows, top to bottom. */
async function rowNames(page: Page): Promise<string[]> {
  const rows = page.getByRole('table').getByRole('row');
  await expect(rows.nth(1)).toBeVisible();
  return rows
    .locator('td:first-child')
    .allTextContents()
    .then((names) => names.map((n) => n.trim()));
}

async function expectRows(page: Page, names: string[]) {
  await expect
    .poll(() => rowNames(page))
    .toEqual(names);
}

test('a user sees only what is shared with them, searches and sorts', async ({
  page,
  baseURL,
}) => {
  await signIn(page, bob);
  await expect(page).toHaveURL(`${basePathOf(baseURL)}/projects`);
  await expectRows(page, [name('alpha'), name('beta'), name('delta')]);

  const beta = page.getByRole('row', { name: new RegExp(name('beta')) });
  await expect(beta).toContainText('Bumped pandas to 2.2');
  await expect(beta).toContainText('you · just now');
  await expect(beta).toContainText(`${bob} (you)`);
  const alpha = page.getByRole('row', { name: new RegExp(name('alpha')) });
  await expect(alpha).toContainText(`${ada} · just now`);
  await expect(alpha.getByRole('cell').nth(2)).toHaveText(ada);

  const search = page.getByRole('searchbox', {
    name: 'Search server projects',
  });
  await search.fill(` ${name('ALP').toUpperCase()} `);
  await expectRows(page, [name('alpha')]);
  await search.fill('zzz');
  await expect(
    page.getByRole('cell', { name: 'No server projects match “zzz”.' }),
  ).toBeVisible();
  await search.fill('');

  const project = page.getByRole('columnheader', { name: 'Project' });
  await expect(project).toHaveAttribute('aria-sort', 'ascending');
  await project.getByRole('button').click();
  await expect(project).toHaveAttribute('aria-sort', 'descending');
  await expectRows(page, [name('delta'), name('beta'), name('alpha')]);

  const latest = page.getByRole('columnheader', { name: 'Latest version' });
  await latest.getByRole('button').click();
  await expect(latest).toHaveAttribute('aria-sort', 'ascending');
  await expectRows(page, [name('delta'), name('beta'), name('alpha')]);
  await latest.getByRole('button').click();
  await expectRows(page, [name('alpha'), name('beta'), name('delta')]);
});

test('an owner deletes a project; a viewer is not offered it and is refused', async ({
  page,
  baseURL,
  playwright,
}) => {
  await signIn(page, bob);
  await expectRows(page, [name('alpha'), name('beta'), name('delta')]);

  // Can view (alpha) and Can edit (delta): no delete in the menu.
  for (const suffix of ['alpha', 'delta']) {
    await page
      .getByRole('button', { name: `More actions for ${name(suffix)}` })
      .click();
    const menu = page.getByRole('menu');
    await expect(menu.getByRole('menuitem')).toHaveText(['Manage access']);
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
  }
  // A call made anyway is refused by the server.
  const request = await playwright.request.newContext();
  const seed = new Seeder(request, baseURL ?? '');
  const alphaId = await seed.projectId(bob, name('alpha'));
  expect(await seed.deleteAs(bob, alphaId)).toEqual({
    status: 403,
    code: 'forbidden',
  });
  await request.dispose();

  // Owner of beta: delete it, typing its name.
  await page
    .getByRole('button', { name: `More actions for ${name('beta')}` })
    .click();
  await page.getByRole('menuitem', { name: 'Delete from server…' }).click();
  const dialog = page.getByRole('dialog', {
    name: `Delete ${name('beta')} from the server?`,
  });
  await expect(dialog).toContainText(
    'Its 3 versions are deleted with it, for everyone, and can’t be recovered. Machines that imported it keep their copies.',
  );
  const confirm = dialog.getByRole('button', { name: 'Delete from server' });
  await expect(confirm).toBeDisabled();
  await dialog
    .getByRole('textbox', { name: `Type ${name('beta')} to confirm` })
    .fill(name('beta'));
  await confirm.click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('Project deleted')).toBeVisible();
  await expectRows(page, [name('alpha'), name('delta')]);

  // Gone on the server too.
  await page.reload();
  await signIn(page, bob);
  await expectRows(page, [name('alpha'), name('delta')]);
});

test('an admin sees every project, and a group that owns one', async ({
  page,
}) => {
  await signIn(page, root, 'admin');
  await page
    .getByRole('searchbox', { name: 'Search server projects' })
    .fill(`e2e-${id}-`);
  await expectRows(page, [name('alpha'), name('delta'), name('gamma')]);
  const gamma = page.getByRole('row', { name: new RegExp(name('gamma')) });
  await expect(gamma.getByRole('cell').nth(2)).toHaveText(
    `${ada}, ${carol} +1`,
  );
  await gamma.getByRole('button', { name: '+1' }).hover();
  await expect(page.getByRole('tooltip')).toHaveText(`${team} (group)`);
  // An admin may delete any project.
  await gamma
    .getByRole('button', { name: `More actions for ${name('gamma')}` })
    .click();
  await expect(
    page.getByRole('menuitem', { name: 'Delete from server…' }),
  ).toBeVisible();
});

for (const theme of ['light', 'dark'] as const) {
  test(`the list passes axe with the menu closed and open in ${theme} mode @a11y`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: theme });
    await signIn(page, ada);
    await expect(page.getByRole('table').getByRole('row')).not.toHaveCount(1);
    // Off the rows: a hovered row's muted fill under the muted "who · when"
    // line is 4.0:1 in dark mode, the prototype's tokens (see the report of
    // https://github.com/nebari-dev/nebi/issues/742 part 5). axe checks the
    // page at rest.
    await page.mouse.move(0, 0);
    const axe = () =>
      new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
        // Base UI's focus guards around an open popup are aria-hidden
        // spans that pass focus on; axe reads them as hidden focusables.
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

    // From the keyboard, so the pointer stays off the rows.
    await page
      .getByRole('button', { name: `More actions for ${name('alpha')}` })
      .focus();
    await page.keyboard.press('Enter');
    const menu = page.getByRole('menu');
    await expect(menu).toBeVisible();
    // Past the menu's fade-in, whose half-transparent text axe would read.
    await menu.evaluate((el) =>
      Promise.all(
        el.getAnimations({ subtree: true }).map((a) => a.finished),
      ),
    );
    expect(serious(await axe())).toEqual([]);
  });
}
