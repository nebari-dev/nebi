// The projects list (part 2 of https://github.com/nebari-dev/nebi/issues/740,
// with https://github.com/nebari-dev/nebi/issues/745) against the real
// nebi-web, its stand-in pixi and the team server. Every project here is
// named with PREFIX and deleted at the end, and the connection is removed,
// so the other specs find nebi-web as they expect it.
import { mkdirSync } from 'node:fs';
import path from 'node:path';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, test } from './fixtures';

// The list's empty cell, an em dash.
const EMPTY = '\u2014';
const PREFIX = 'e2e-plist';
const stamp = Date.now().toString(36);

const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('pageerror', (error) => problems.push(error.message));
});

test.afterAll(async ({ nebi }) => {
  const client = await nebi.api();
  const list = (await (await client.get('projects')).json()) as {
    projects: { id: string; name: string }[];
  };
  for (const project of list.projects) {
    if (project.name.startsWith(PREFIX)) {
      await client.delete(`projects/${project.id}?delete_files=true`);
    }
  }
  await client.delete('server');
});

/** A row of the table, by its project's name. */
function row(page: Page, name: string): Locator {
  return page
    .getByRole('row')
    .filter({ has: page.getByRole('link', { name, exact: true }) });
}

/** The names of the rows on screen, in order. */
async function names(page: Page): Promise<string[]> {
  return page
    .getByRole('rowgroup')
    .nth(1)
    .getByRole('row')
    .locator('td:first-child')
    .allTextContents();
}

async function readProject(client: APIRequestContext, id: string) {
  return (await (await client.get(`projects/${id}`)).json()) as {
    latest_version_id: string;
    path: string;
  };
}

test('the list: search, sort, install, Install latest, uninstall, the server columns and delete', async ({
  page,
  nebi,
}) => {
  test.setTimeout(120_000);
  const alphaName = `${PREFIX}-alpha-${stamp}`;
  const betaName = `${PREFIX}-beta-${stamp}`;
  const alpha = await nebi.createProject(alphaName);
  const beta = await nebi.createProject(betaName);
  await nebi.waitForJob(alpha.job.id);
  await nebi.waitForJob(beta.job.id);

  await nebi.signIn(page);
  await expect(row(page, alphaName)).toBeVisible();
  await expect(row(page, betaName)).toBeVisible();
  // Created and not installed: no version, no size, Install, no server.
  const alphaCells = row(page, alphaName).getByRole('cell');
  await expect(alphaCells.nth(1)).toHaveText(EMPTY);
  await expect(
    alphaCells.nth(2).getByRole('button', { name: 'Install' }),
  ).toBeVisible();
  await expect(alphaCells.nth(4)).toHaveText(EMPTY);

  // Search narrows the list as the user types; nothing matching says so.
  const search = page.getByRole('searchbox', { name: 'Search projects' });
  await search.fill(` ${PREFIX.toUpperCase()} `);
  expect(await names(page)).toEqual([alphaName, betaName]);
  await search.fill('-beta-');
  expect(await names(page)).toEqual([betaName]);
  await search.fill('no-such-project-zz');
  await expect(
    page.getByRole('cell', { name: 'No projects match “no-such-project-zz”.' }),
  ).toBeVisible();

  // Sort by name, then flip it.
  await search.fill(PREFIX);
  const nameHeader = page.getByRole('columnheader', { name: 'Project name' });
  await expect(nameHeader).toHaveAttribute('aria-sort', 'ascending');
  await page.getByRole('button', { name: 'Project name' }).click();
  await expect(nameHeader).toHaveAttribute('aria-sort', 'descending');
  expect(await names(page)).toEqual([betaName, alphaName]);

  // The search and the sort last while the window is open.
  await page.getByRole('link', { name: alphaName, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`/projects/${alpha.project.id}$`));
  await page.getByRole('banner').getByRole('link', { name: 'Projects' }).click();
  await expect(search).toHaveValue(PREFIX);
  await expect(nameHeader).toHaveAttribute('aria-sort', 'descending');
  expect(await names(page)).toEqual([betaName, alphaName]);

  // Install from the row: the job's toast, then Uninstall and the version.
  // The stand-in pixi installs nothing, and nebi reads a project as
  // installed only with its environment on disk: the test makes the
  // directory pixi would. Uninstall removes it, as it would pixi's.
  const client = await nebi.api();
  mkdirSync(
    path.join((await readProject(client, alpha.project.id)).path, '.pixi', 'envs'),
    { recursive: true },
  );
  await row(page, alphaName).getByRole('button', { name: 'Install' }).click();
  await expect(
    row(page, alphaName).getByRole('button', { name: 'Uninstall' }),
  ).toBeVisible({ timeout: 30_000 });
  await expect(alphaCells.nth(1)).toContainText('First version');
  await expect(
    page.getByRole('region', { name: 'Notifications' }).getByText(
      'Version installed',
    ),
  ).toBeVisible();

  // A newer version arrives: Install latest takes Uninstall's place, and
  // says what it installs and replaces.
  const created = await client.post(`projects/${alpha.project.id}/versions`, {
    data: {
      from_version_id: (await readProject(client, alpha.project.id))
        .latest_version_id,
      description: 'Added numpy',
      spec: {
        platforms: ['linux-64', 'osx-arm64'],
        channels: ['conda-forge'],
        packages: [
          { name: 'python', operator: '>=', constraint: '3.11' },
          { name: 'numpy' },
        ],
      },
    },
  });
  expect(created.ok(), await created.text()).toBe(true);
  await nebi.waitForJob(((await created.json()) as { job: { id: string } }).job.id);
  const installLatest = row(page, alphaName).getByRole('button', {
    name: 'Install latest',
  });
  await expect(installLatest).toBeVisible({ timeout: 30_000 });
  await installLatest.hover();
  await expect(page.getByRole('tooltip')).toContainText(
    /Installs “Added numpy” \([0-9a-f]{7}\)\. Replaces “First version” \([0-9a-f]{7}\) on disk\./,
  );
  await installLatest.click();
  await expect(
    row(page, alphaName).getByRole('button', { name: 'Uninstall' }),
  ).toBeVisible({ timeout: 30_000 });
  await expect(alphaCells.nth(1)).toContainText('Added numpy');

  // Uninstall asks first, then the row offers Install again.
  await row(page, alphaName).getByRole('button', { name: 'Uninstall' }).click();
  const uninstall = page.getByRole('dialog', {
    name: 'Uninstall this version?',
  });
  await expect(uninstall).toContainText('Added numpy');
  await uninstall.getByRole('button', { name: 'Uninstall' }).click();
  await expect(
    row(page, alphaName).getByRole('button', { name: 'Install' }),
  ).toBeVisible({ timeout: 30_000 });
  await expect(alphaCells.nth(1)).toHaveText(EMPTY);

  // Pushed to the team server: the Server project column names it, and
  // Server status is empty while all is well.
  await nebi.connectToTeamServer('e2e.plist');
  const pushed = await client.post(`projects/${beta.project.id}/push`, {
    data: { server_name: `${betaName}-srv` },
  });
  expect(pushed.ok(), await pushed.text()).toBe(true);
  await nebi.waitForJob(((await pushed.json()) as { job: { id: string } }).job.id);
  await page.reload();
  const betaCells = row(page, betaName).getByRole('cell');
  await expect(betaCells.nth(4)).toHaveText(`${betaName}-srv`);
  await expect(betaCells.nth(5)).toHaveText('');
  await expect(row(page, alphaName).getByRole('cell').nth(4)).toHaveText(EMPTY);
  // A reload cleared the search and the sort.
  await expect(search).toHaveValue('');
  await expect(nameHeader).toHaveAttribute('aria-sort', 'ascending');

  // Delete from the row's menu, keeping the files.
  const more = row(page, alphaName).getByRole('button', {
    name: `More actions for ${alphaName}`,
  });
  await more.click();
  await page.getByRole('menuitem', { name: 'Delete project…' }).click();
  const remove = page.getByRole('dialog', { name: 'Delete this project?' });
  await expect(remove).toContainText(alpha.project.name);
  await remove.getByRole('button', { name: 'Cancel' }).click();
  await expect(more).toBeFocused();
  await more.click();
  await page.getByRole('menuitem', { name: 'Delete project…' }).click();
  await remove.getByRole('button', { name: 'Delete project' }).click();
  await expect(row(page, alphaName)).toHaveCount(0);
  await expect(
    page.getByRole('region', { name: 'Notifications' }).getByText(
      'Project deleted',
    ),
  ).toBeVisible();

  // Delete with its folder: a watched job.
  await row(page, betaName)
    .getByRole('button', { name: `More actions for ${betaName}` })
    .click();
  await page.getByRole('menuitem', { name: 'Delete project…' }).click();
  await expect(remove).toContainText('The project on the server stays.');
  await remove
    .getByRole('checkbox', { name: 'Also delete the project folder' })
    .check();
  await remove.getByRole('button', { name: 'Delete project' }).click();
  await expect(row(page, betaName)).toHaveCount(0);

  expect(problems).toEqual([]);
});

test('the list passes axe in light and dark @a11y', async ({ page, nebi }) => {
  const name = `${PREFIX}-a11y-${stamp}`;
  const { job } = await nebi.createProject(name);
  await nebi.waitForJob(job.id);
  await nebi.signIn(page);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.reload();
    await expect(row(page, name)).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
    await row(page, name)
      .getByRole('button', { name: `More actions for ${name}` })
      .click();
    await page.getByRole('menuitem', { name: 'Delete project…' }).click();
    await expect(
      page.getByRole('dialog', { name: 'Delete this project?' }),
    ).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
    await page.keyboard.press('Escape');
  }
  expect(problems).toEqual([]);
});
