// Comparing two versions (part 9 of https://github.com/nebari-dev/nebi/issues/740,
// the screen of https://github.com/nebari-dev/nebi/issues/741) against a
// real nebi-web with the stand-in pixi, whose lock follows the pixi.toml:
// two versions with other constraints resolve other packages. A version
// recorded from the project directory keeps the pixi.lock written there,
// so a package with no size and a lock in an old format are real too.
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import type { APIRequestContext } from '@playwright/test';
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

// Each test deletes the projects it made, so the next spec starts with none
// (shell.spec.ts expects an empty list).
const made: string[] = [];
test.afterEach(async ({ nebi }) => {
  const client = await nebi.api();
  for (const id of made.splice(0)) await client.delete(`projects/${id}`);
});

interface Version {
  id: string;
  description: string;
}

async function json<T>(response: Awaited<ReturnType<APIRequestContext['get']>>) {
  expect(response.ok(), await response.text()).toBe(true);
  return (await response.json()) as T;
}

/**
 * A project with two versions: "First version" (python >=3.11) and "Added
 * numpy" (python >=3.12, numpy >=2.0), each on linux-64 and osx-arm64.
 */
async function twoVersions(nebi: Nebi, name: string) {
  const { project, job } = await nebi.createProject(name);
  made.push(project.id);
  await nebi.waitForJob(job.id);
  const client = await nebi.api();
  const [first] = (
    await json<{ versions: Version[] }>(
      await client.get(`projects/${project.id}/versions`),
    )
  ).versions;
  const created = await json<{ job: { id: string } }>(
    await client.post(`projects/${project.id}/versions`, {
      data: {
        from_version_id: first.id,
        description: 'Added numpy',
        spec: {
          platforms: ['linux-64', 'osx-arm64'],
          channels: ['conda-forge'],
          packages: [
            { name: 'python', operator: '>=', constraint: '3.12' },
            { name: 'numpy', operator: '>=', constraint: '2.0' },
          ],
        },
      },
    }),
  );
  await nebi.waitForJob(created.job.id);
  const versions = (
    await json<{ versions: Version[] }>(
      await client.get(`projects/${project.id}/versions`),
    )
  ).versions;
  const second = versions.find((v) => v.description === 'Added numpy');
  expect(second).toBeDefined();
  const detail = await json<{ path: string }>(
    await client.get(`projects/${project.id}`),
  );
  return {
    client,
    project: { ...project, path: detail.path },
    first,
    second: second as Version,
  };
}

/** Records the project directory, with these files, as a version. */
async function record(
  client: APIRequestContext,
  project: { id: string; path: string },
  files: { manifest: string; lock: string },
  description: string,
) {
  writeFileSync(path.join(project.path, 'pixi.toml'), files.manifest);
  writeFileSync(path.join(project.path, 'pixi.lock'), files.lock);
  const created = await json<{ version: Version }>(
    await client.post(`projects/${project.id}/working-copy/record`, {
      data: { description },
    }),
  );
  return created.version;
}

const short = (v: Version) => v.id.slice(0, 7);

/**
 * Picks an option of one of the screen's pickers, and waits until its list
 * has closed. A closed list stays in the page, hidden, with the same
 * options as the next picker's: a click sent while it closes can settle on
 * its option and wait for it forever.
 */
async function choose(page: Page, picker: string, option: string | RegExp) {
  await page.getByRole('combobox', { name: picker }).click();
  await page.getByRole('option', { name: option }).click();
  await expect(page.getByRole('listbox')).toHaveCount(0);
}

test('compare from a version, pick versions and a platform, and exit', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, first, second } = await twoVersions(nebi, 'e2e-compare');

  // Compare in the toolbar of the first version: it is the base.
  await page.goto(`/projects/${project.id}/versions/${first.id}`);
  const details = page.getByRole('region', { name: /^“First version” \(/ });
  await details.getByRole('button', { name: 'Compare' }).click();
  await expect(page).toHaveURL(
    new RegExp(`/projects/${project.id}/compare\\?from=${first.id}$`),
  );
  await expect(
    page.getByRole('heading', { level: 2, name: 'Compare versions' }),
  ).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Base' })).toContainText(
    `“First version” (${short(first)})`,
  );
  await expect(page.getByRole('combobox', { name: 'Compare to' })).toContainText(
    `“Added numpy” (${short(second)})`,
  );

  // The requested packages: numpy added, python's requirement changed.
  await expect(
    page.getByRole('group', { name: 'Summary of changes' }),
  ).toHaveText('+1−0~1');
  const requested = page.getByRole('table', { name: /^Requested packages,/ });
  await expect(requested.getByRole('row')).toHaveCount(3);
  await expect(requested.getByRole('row').nth(1)).toHaveText(
    '\u20141+numpy2.0.0',
  );
  await expect(requested.getByRole('row').nth(2)).toHaveText(
    '1~python>=3.11 · 3.11.02~python>=3.12 · 3.12.0',
  );

  // The resolved packages of the first platform: libfake and openssl are
  // the same; numpy's size is in the lock, python's did not change.
  const linux = page.getByRole('region', {
    name: 'Resolved packages on linux-64',
    exact: true,
  });
  await expect(linux).toContainText(
    '1 added, 0 removed, 1 changed, 2 unchanged.',
  );
  await expect(linux).toContainText('Download size change: +2.3 MB.');
  await expect(
    linux.getByRole('table').getByRole('row').nth(1),
  ).toHaveText('\u2014+numpy2.0.0 · 2.3 MB');

  // Another platform; the URL keeps it.
  await choose(page, 'Platform', 'osx-arm64');
  await expect(
    page.getByRole('region', {
      name: 'Resolved packages on osx-arm64',
      exact: true,
    }),
  ).toContainText('1 added, 0 removed, 1 changed, 2 unchanged.');
  await expect(page).toHaveURL(/platform=osx-arm64/);

  // The other way round: numpy removed.
  await choose(page, 'Base', /Added numpy/);
  await choose(page, 'Compare to', /First version/);
  await expect(
    page.getByRole('group', { name: 'Summary of changes' }),
  ).toHaveText('+0−1~1');
  await expect(page).toHaveURL(new RegExp(`base=${second.id}&to=${first.id}`));

  // The same version on both sides: no changes.
  await choose(page, 'Compare to', /Added numpy/);
  await expect(
    page.getByRole('group', { name: 'Summary of changes' }),
  ).toHaveText('No changes');
  await expect(
    page.getByRole('region', {
      name: 'Resolved packages on osx-arm64',
      exact: true,
    }),
  ).toContainText('No resolved package differs on osx-arm64.');

  // Exit goes back to the version Compare was opened from.
  await page.getByRole('button', { name: 'Exit Compare' }).click();
  await expect(page).toHaveURL(
    new RegExp(`/projects/${project.id}/versions/${first.id}$`),
  );
  expect(problems).toEqual([]);
});

test('a package with no recorded size, and a lock Nebi does not read', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { client, project, first, second } = await twoVersions(
    nebi,
    'e2e-compare-locks',
  );
  const manifest = await (
    await client.get(`projects/${project.id}/versions/${second.id}/pixi.toml`)
  ).text();
  const lock = await (
    await client.get(`projects/${project.id}/versions/${second.id}/pixi.lock`)
  ).text();

  // The second version's lock with a package pixi.lock gives no size, as
  // PyPI packages usually have none.
  const url = (platform: string) =>
    `https://conda.anaconda.org/conda-forge/${platform}/mystery-0.1.0-h0000000_0.conda`;
  let unsized = lock;
  for (const platform of ['linux-64', 'osx-arm64']) {
    unsized = unsized.replace(
      `      ${platform}:\n`,
      `      ${platform}:\n      - conda: ${url(platform)}\n`,
    );
    unsized += `- conda: ${url(platform)}\n  sha256: ${'a'.repeat(64)}\n  md5: ${'b'.repeat(32)}\n  license: MIT\n  timestamp: 1770939786096\n`;
  }
  const mystery = await record(
    client,
    project,
    { manifest, lock: unsized },
    'Added mystery by hand',
  );
  const oldLock = await record(
    client,
    project,
    { manifest, lock: 'version: 5\nenvironments: {}\npackages: []\n' },
    'Old lock format',
  );

  // From the first version: numpy and mystery added, mystery without a
  // size, so the change is at least numpy's size.
  await page.goto(
    `/projects/${project.id}/compare?base=${first.id}&to=${mystery.id}&platform=linux-64`,
  );
  const linux = page.getByRole('region', {
    name: 'Resolved packages on linux-64',
    exact: true,
  });
  await expect(linux).toContainText(
    '2 added, 0 removed, 1 changed, 2 unchanged.',
  );
  await expect(linux).toContainText(
    'Download size change: at least +2.3 MB. 1 of 3 packages that differ has no recorded size.',
  );
  await expect(linux.getByRole('row', { name: /added mystery/ })).toContainText(
    'size unknown',
  );

  // Only the unsized package differs: no number.
  await page.goto(
    `/projects/${project.id}/compare?base=${second.id}&to=${mystery.id}`,
  );
  await expect(
    page.getByRole('region', {
      name: 'Resolved packages on linux-64',
      exact: true,
    }),
  ).toContainText(
    'Download size change: not recorded. pixi.lock has no size for the packages that differ.',
  );
  await expect(
    page.getByRole('group', { name: 'Summary of changes' }),
  ).toHaveText('+0−0~0');

  // A lock in a format Nebi does not read: the requested packages are
  // still compared, and the page says which side and why.
  await page.goto(
    `/projects/${project.id}/compare?base=${first.id}&to=${oldLock.id}`,
  );
  const alert = page.getByRole('alert');
  await expect(alert).toContainText('The resolved packages aren’t compared');
  await expect(alert).toContainText(
    `The pixi.lock of “Old lock format” (${short(oldLock)}) is in a format Nebi doesn’t read`,
  );
  await expect(
    page.getByRole('group', { name: 'Summary of changes' }),
  ).toHaveText('+1−0~1');
  await expect(page.getByRole('combobox', { name: 'Platform' })).toHaveCount(0);
  expect(problems).toEqual([]);
});

test('the compare screen passes axe in light and dark @a11y', async ({
  page,
  nebi,
}) => {
  await nebi.signIn(page);
  const { project, first, second } = await twoVersions(
    nebi,
    'e2e-compare-a11y',
  );
  for (const theme of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.goto(
      `/projects/${project.id}/compare?base=${first.id}&to=${second.id}`,
    );
    await expect(
      page.getByRole('region', {
      name: 'Resolved packages on linux-64',
      exact: true,
    }),
    ).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
    await page.getByRole('combobox', { name: 'Base' }).click();
    await expect(page.getByRole('listbox')).toBeVisible();
    await expectNoCriticalOrSeriousA11yViolations(page);
    await page.keyboard.press('Escape');
  }
  expect(problems).toEqual([]);
});
