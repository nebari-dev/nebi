// The project page (part 4 of https://github.com/nebari-dev/nebi/issues/740)
// against a real nebi-web with the stand-in pixi: the header, the versions
// rail, the details, the files, tags, and deleting the project.
import { rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { expectNoCriticalOrSeriousA11yViolations } from '../e2e/helpers';
import { expect, test } from './fixtures';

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

// Each test deletes the projects it made, so the next spec starts with none
// (shell.spec.ts expects an empty list).
const made: string[] = [];
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  for (const id of made.splice(0)) await client.delete(`projects/${id}`);
});

test('the project page: header, versions, details, files, tags and delete', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, job } = await nebi.createProject('e2e-detail');
  made.push(project.id);
  await nebi.waitForJob(job.id);
  await page.goto(`/projects/${project.id}`);

  await expect(
    page.getByRole('heading', { level: 1, name: 'e2e-detail' }),
  ).toBeVisible();
  await expect(page.getByText(project.path)).toBeVisible();
  const history = page.getByRole('navigation', { name: 'Version history' });
  await expect(history.getByRole('link')).toHaveCount(1);
  const details = page.getByRole('region', { name: /^“First version” \(/ });
  await expect(
    details.getByRole('heading', { level: 2, name: 'First version' }),
  ).toBeVisible();
  // Not linked: no Pull, no Unlink; Share is disabled.
  await expect(page.getByRole('button', { name: 'Pull' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Share' })).toBeDisabled();
  // The only version can't be deleted.
  await expect(
    details.getByRole('button', { name: 'Delete version' }),
  ).toBeDisabled();

  // The specification from the version's pixi.toml.
  await expect(details.getByText('linux-64, osx-arm64')).toBeVisible();
  await expect(details.getByRole('tab', { name: 'Specified (1)' })).toBeVisible();
  await expect(details.getByRole('cell', { name: 'python' })).toBeVisible();
  await expect(details.getByRole('cell', { name: '>=3.11' })).toBeVisible();
  // The resolved packages, from the lock the stand-in pixi makes up:
  // python at the version its constraint names, and two packages nobody
  // asked for.
  await expect(details.getByRole('cell', { name: '3.11.0' })).toBeVisible();
  await details.getByRole('tab', { name: 'All Resolved (3)' }).click();
  await expect(details.getByRole('cell', { name: 'libfake' })).toBeVisible();
  await expect(details.getByRole('cell', { name: 'openssl' })).toBeVisible();
  await details.getByRole('tab', { name: /^Specified/ }).click();

  // pixi.toml in its dialog.
  await details.getByRole('button', { name: 'Files' }).click();
  await page.getByRole('menuitem', { name: 'View pixi.toml' }).click();
  const file = page.getByRole('dialog', { name: 'pixi.toml' });
  await expect(file.getByText('[workspace]')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(file).toHaveCount(0);
  // The archive is a plain download in a browser.
  await details.getByRole('button', { name: 'Files' }).click();
  await expect(
    page.getByRole('menuitem', { name: 'Download pixi.toml and pixi.lock (.zip)' }),
  ).toHaveAttribute('href', new RegExp(`/projects/${project.id}/versions/[0-9a-f]{64}/archive$`));
  await page.keyboard.press('Escape');

  // A tag, added from Edit tags, then removed.
  await details.getByRole('button', { name: 'Edit tags' }).click();
  const tags = page.getByRole('dialog', { name: 'Edit tags' });
  await tags.getByRole('textbox', { name: 'Find or add a tag' }).fill('e2e-tag');
  await page.keyboard.press('Enter');
  await expect(
    tags.getByRole('button', { name: 'e2e-tag', pressed: true }),
  ).toBeVisible();
  await expect(details.getByText('e2e-tag', { exact: true })).toBeVisible();
  await expect(history.getByRole('link')).toContainText('e2e-tag');
  await tags.getByRole('button', { name: 'e2e-tag', pressed: true }).click();
  await expect(details.getByText('e2e-tag', { exact: true })).toHaveCount(0);
  await page.keyboard.press('Escape');

  // Hide and show the versions.
  await page.getByRole('button', { name: 'Hide versions' }).click();
  await expect(page.getByRole('searchbox', { name: 'Search versions' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Show versions' }).click();
  await expect(page.getByRole('searchbox', { name: 'Search versions' })).toBeVisible();

  // Delete the project, keeping its folder.
  await page.getByRole('button', { name: 'Delete project' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete this project?' });
  await expect(dialog).toContainText('e2e-detail');
  await dialog.getByRole('button', { name: 'Delete project' }).click();
  await expect(page).toHaveURL(/\/projects$/);
  await expect(page.getByRole('link', { name: 'e2e-detail' })).toHaveCount(0);
  made.length = 0;
  expect(problems).toEqual([]);
});

test('the install strip counts the packages in place and names the last (c14)', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, job } = await nebi.createProject('e2e-detail-progress');
  made.push(project.id);
  await nebi.waitForJob(job.id);
  // The stand-in pixi holds the install and puts one package in place
  // every 200 ms, the last only once it is let go: python, libfake and
  // openssl, the conda packages of its lock.
  const hold = path.join(project.path, '.e2e-hold');
  const details = page.getByRole('region', { name: /^“First version” \(/ });
  writeFileSync(hold, '');
  try {
    await page.goto(`/projects/${project.id}`);
    await details.getByRole('button', { name: 'Install', exact: true }).click();
    const strip = details
      .getByRole('status')
      .filter({ hasText: 'Installing ·' });
    await expect(strip).toContainText(
      /Installing · installing packages \(2 of 3\)/,
      { timeout: 30_000 },
    );
    await expect(strip).toContainText(
      /(libfake|openssl|python) [\d.]+ · conda-forge/,
    );
    // For a side-by-side with the prototype's c14, when asked for.
    const parity = process.env.NEBI_PARITY_DIR;
    if (parity) {
      await page.setViewportSize({ width: 1440, height: 900 });
      await page.screenshot({ path: path.join(parity, 'c14-installing.png') });
    }
  } finally {
    rmSync(hold, { force: true });
  }
  await expect(
    details.getByText('Installed · ready to use on this machine'),
  ).toBeVisible({ timeout: 30_000 });
  expect(problems).toEqual([]);
});

test('the project page passes axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, job } = await nebi.createProject('e2e-detail-a11y');
  made.push(project.id);
  await nebi.waitForJob(job.id);
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.goto(`/projects/${project.id}`);
    await expect(
      page.getByRole('region', { name: /^“First version” \(/ }),
    ).toBeVisible();
    await expect(page.getByRole('cell', { name: 'python' })).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
  }
  expect(problems).toEqual([]);
});
