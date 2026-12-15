// Fixes 1, 2, 3 and 11 of the first parity review of the client UI
// (https://github.com/nebari-dev/nebi/issues/740) against the real
// nebi-web, its stand-in pixi and the team server. Every project here is
// named with PREFIX and deleted at the end, and the connection is removed,
// so the other specs find nebi-web as they expect it.
import { rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { expect, test } from './fixtures';

const EMPTY = '\u2014';
const PREFIX = 'e2e-parity';
const stamp = Date.now().toString(36);

const problems: string[] = [];
test.beforeEach(({ page }) => {
  problems.length = 0;
  page.on('pageerror', (error) => problems.push(error.message));
});

test.afterAll(async ({ nebi }) => {
  const client = await nebi.api();
  const list = (await (await client.get('projects')).json()) as {
    projects: { id: string; name: string; path: string }[];
  };
  for (const project of list.projects) {
    if (project.name.startsWith(PREFIX)) {
      rmSync(path.join(project.path, '.e2e-hold'), { force: true });
      const response = await client.delete(
        `projects/${project.id}?delete_files=true`,
      );
      if (response.status() === 202) {
        const { job } = (await response.json()) as { job: { id: string } };
        await nebi.waitForJob(job.id).catch(() => undefined);
      }
    }
  }
  await client.delete('server');
});

function row(page: Page, name: string): Locator {
  return page
    .getByRole('row')
    .filter({ has: page.getByRole('link', { name, exact: true }) });
}

type Response = Awaited<ReturnType<APIRequestContext['get']>>;
async function ok<T>(response: Response): Promise<T> {
  expect(response.ok(), await response.text()).toBe(true);
  return (await response.json()) as T;
}

interface Project {
  id: string;
  path: string;
  latest_version_id: string;
  state: string;
}

const readProject = async (client: APIRequestContext, id: string) =>
  ok<Project>(await client.get(`projects/${id}`));

async function install(
  client: APIRequestContext,
  nebi: { waitForJob: (id: string) => Promise<unknown> },
  id: string,
) {
  const { job } = await ok<{ job: { id: string } }>(
    await client.post(`projects/${id}/install`, { data: {} }),
  );
  await nebi.waitForJob(job.id);
}

/** A new version on the latest, through the client API. */
async function newVersion(
  client: APIRequestContext,
  nebi: { waitForJob: (id: string) => Promise<unknown> },
  id: string,
  description: string,
) {
  const latest = (await readProject(client, id)).latest_version_id;
  const made = await ok<{ job?: { id: string } }>(
    await client.post(`projects/${id}/versions`, {
      data: { from_version_id: latest, description },
    }),
  );
  if (made.job?.id) await nebi.waitForJob(made.job.id);
}

test('fix 1: the Delete dialog stays in the window with a long name and path', async ({
  page,
  nebi,
}) => {
  const client = await nebi.api();
  // The longest name the API takes: 63 characters.
  const name = `${PREFIX}-long-${stamp}-`.padEnd(62, 'x').concat('z');
  const base = path.join(nebi.state.root, 'parity-long');
  const folder = path.join(
    base,
    'a-folder-name-with-no-spaces-to-break-on-'.repeat(4),
    name,
  );
  const { job } = await ok<{ job: { id: string } }>(
    await client.post('projects', {
      data: {
        name,
        path: folder,
        description: 'First version',
        spec: {
          platforms: ['linux-64', 'osx-arm64'],
          channels: ['conda-forge'],
          packages: [{ name: 'python', operator: '>=', constraint: '3.11' }],
        },
      },
    }),
  );
  await nebi.waitForJob(job.id);
  await page.setViewportSize({ width: 1280, height: 800 });
  await nebi.signIn(page);
  await row(page, name)
    .getByRole('button', { name: `More actions for ${name}` })
    .click();
  await page.getByRole('menuitem', { name: 'Delete project…' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete this project?' });
  await expect(dialog).toContainText(folder);
  const box = await dialog.boundingBox();
  expect(box).not.toBeNull();
  if (!box) return;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(1280);
  // Nothing inside the dialog runs past its edge.
  const overflow = await dialog.evaluate((el) => {
    const right = el.getBoundingClientRect().right;
    return [...el.querySelectorAll('*')]
      .filter((child) => child.getBoundingClientRect().right > right + 1)
      .map((child) => child.textContent?.slice(0, 40));
  });
  expect(overflow).toEqual([]);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  expect(problems).toEqual([]);
});

test('fixes 3 and 11: no size until installed, and a row installing keeps its version', async ({
  page,
  nebi,
}) => {
  test.setTimeout(120_000);
  const client = await nebi.api();
  const heldName = `${PREFIX}-held-${stamp}`;
  const otherName = `${PREFIX}-other-${stamp}`;
  const held = await nebi.createProject(heldName);
  const other = await nebi.createProject(otherName);
  await nebi.waitForJob(held.job.id);
  await nebi.waitForJob(other.job.id);

  await nebi.signIn(page);
  const heldCells = row(page, heldName).getByRole('cell');
  // Fix 3: created, not installed: no installed size.
  await expect(row(page, heldName)).toBeVisible();
  await expect(heldCells.nth(3)).toHaveText(EMPTY);

  await install(client, nebi, held.project.id);
  await newVersion(client, nebi, held.project.id, 'Second version');
  await page.reload();
  const installLatest = row(page, heldName).getByRole('button', {
    name: 'Install latest',
  });
  await expect(installLatest).toBeVisible({ timeout: 30_000 });
  await expect(heldCells.nth(1)).toContainText('First version');
  const size = (await heldCells.nth(3).textContent()) ?? '';
  expect(size).not.toBe(EMPTY);
  // Never wraps between the number and the unit.
  expect(size).toMatch(/^[\d.]+\u00a0[kMGT]?B$/);

  // Fix 11: the install is held running; the row keeps "First version",
  // and its size, until the install ends.
  const { path: dir } = await readProject(client, held.project.id);
  writeFileSync(path.join(dir, '.e2e-hold'), '');
  try {
    await installLatest.click();
    await expect(
      heldCells.nth(2).getByRole('button', { name: /Installing/ }),
    ).toBeVisible({ timeout: 30_000 });
    await expect
      .poll(async () => (await readProject(client, held.project.id)).state)
      .toBe('installing');
    // Past a refetch of the list.
    await page.waitForTimeout(2500);
    await expect(heldCells.nth(1)).toContainText('First version');
    await expect(heldCells.nth(3)).toHaveText(size);
    // The other rows' Install stays enabled (an open decision).
    await expect(
      row(page, otherName).getByRole('button', { name: 'Install' }),
    ).toBeEnabled();
  } finally {
    rmSync(path.join(dir, '.e2e-hold'), { force: true });
  }
  await expect(heldCells.nth(1)).toContainText('Second version', {
    timeout: 30_000,
  });
  // Fix 6: the toast names the version installed.
  await expect(
    page
      .getByRole('region', { name: 'Notifications' })
      .getByText(/^“Second version” \([0-9a-f]{7}\)\. Ready to use on this machine\.$/),
  ).toBeVisible();
  expect(problems).toEqual([]);
});

test('fix 2: a new version is selected when its job ends, and its toast offers Push to server', async ({
  page,
  nebi,
}) => {
  test.setTimeout(120_000);
  const client = await nebi.api();
  const name = `${PREFIX}-push-${stamp}`;
  const { project, job } = await nebi.createProject(name);
  await nebi.waitForJob(job.id);
  await nebi.connectToTeamServer('e2e.parity');
  const pushed = await ok<{ job: { id: string } }>(
    await client.post(`projects/${project.id}/push`, {
      data: { server_name: `${name}-srv` },
    }),
  );
  await nebi.waitForJob(pushed.job.id);

  await nebi.signIn(page);
  await page.goto(`/projects/${project.id}/versions/new`);
  await page.getByRole('textbox', { name: 'Package name' }).fill('numpy');
  await page.getByRole('button', { name: 'Add package' }).click();
  await page.getByRole('button', { name: 'Create version' }).click();

  // The page goes back to the project; once the job ends, the new version
  // is selected and the toast names it and where it came from (c17).
  const added = page.getByRole('region', { name: /^“Added numpy” \(/ });
  await expect(added).toBeVisible({ timeout: 30_000 });
  await expect(page).toHaveURL(
    new RegExp(`/projects/${project.id}/versions/[0-9a-f]+$`),
  );
  const notifications = page.getByRole('region', { name: 'Notifications' });
  const toast = notifications
    .locator('[data-slot="toast"]')
    .filter({ hasText: 'Version created' });
  await expect(toast).toContainText(
    /“Added numpy” \([0-9a-f]{7}\), from “First version” \([0-9a-f]{7}\)/,
  );
  await toast.getByRole('button', { name: 'Push to server' }).click();
  // The push runs: the version is on the server afterwards.
  await expect
    .poll(
      async () => {
        const { versions } = await ok<{
          versions: { description: string; sync_state?: string }[];
        }>(await client.get(`projects/${project.id}/versions`));
        return versions.find((v) => v.description === 'Added numpy')
          ?.sync_state;
      },
      { timeout: 30_000 },
    )
    .toBe('on_server');
  expect(problems).toEqual([]);
});
